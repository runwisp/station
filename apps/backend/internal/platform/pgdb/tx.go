package pgdb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"math/rand/v2"
	"net"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// TxBeginner is what RunTx needs: a *sql.DB, or a core.OrgDB handle.
type TxBeginner interface {
	BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error)
}

// txAttempts bounds RunTx's retries of a transaction Postgres aborted.
const txAttempts = 5

// RunTx runs fn in a SERIALIZABLE transaction and commits if fn returns nil.
// When it fails with a retryable error the whole transaction runs again after
// a short jittered pause, up to txAttempts times. fn may therefore run more
// than once: it must reset any state it builds outside itself.
func RunTx(ctx context.Context, db TxBeginner, fn func(*sql.Tx) error) error {
	for attempt := 1; ; attempt++ {
		err := runTxOnce(ctx, db, fn)
		if err == nil || attempt == txAttempts || !retryable(err) {
			return err
		}
		pause := time.Duration(rand.Int64N(int64(5*time.Millisecond) << attempt))
		select {
		case <-ctx.Done():
			return err
		case <-time.After(pause):
		}
	}
}

func runTxOnce(ctx context.Context, db TxBeginner, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// retryable reports a serialization failure (40001) or deadlock (40P01), or a
// unique (23505) or exclusion (23P01) violation, which under SERIALIZABLE can
// stand for a serialization failure: a check-then-insert racing a concurrent
// insert sees the duplicate key, and the rerun's check finds the committed
// row. The Postgres docs advise retrying these too. A violation the repo
// already mapped to core.ErrConflict no longer carries the *pgconn.PgError,
// so it returns at once.
func retryable(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case "40001", "40P01", "23505", "23P01":
		return true
	}
	return false
}

// Transient reports an error a later retry may clear: ctx ending, a lost or
// refused connection, the server shutting down or out of connections, or
// conflicts RunTx gave up on. Constraint violations are not: past RunTx's
// retries they are taken to be real and would repeat.
func Transient(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, driver.ErrBadConn) || pgconn.Timeout(err) || pgconn.SafeToRetry(err) {
		return true
	}
	if _, ok := errors.AsType[*pgconn.ConnectError](err); ok {
		return true
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return true
	}
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return false
	}
	switch pgErr.Code {
	case "40001", "40P01", "53300", "57014", "57P01", "57P02", "57P03":
		return true
	}
	return strings.HasPrefix(pgErr.Code, "08")
}
