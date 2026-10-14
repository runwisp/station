package pgdb_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

func TestRunTxRetries(t *testing.T) {
	db := dbtest.Org(t)
	ctx := context.Background()
	failWith := func(code string, times int) (func(*sql.Tx) error, *int) {
		calls := 0
		return func(tx *sql.Tx) error {
			calls++
			if _, err := tx.ExecContext(ctx, `SELECT 1`); err != nil {
				return err
			}
			if calls <= times {
				return &pgconn.PgError{Code: code}
			}
			return nil
		}, &calls
	}

	for _, code := range []string{"40001", "40P01", "23505", "23P01"} {
		fn, calls := failWith(code, 2)
		if err := pgdb.RunTx(ctx, db, fn); err != nil || *calls != 3 {
			t.Errorf("%s twice: err %v after %d calls, want success on the 3rd", code, err, *calls)
		}
	}
	fn, calls := failWith("40001", 100)
	if err := pgdb.RunTx(ctx, db, fn); err == nil || *calls != 5 {
		t.Errorf("always failing: err %v after %d calls, want an error after 5", err, *calls)
	}
	fn, calls = failWith("23503", 1)
	var pgErr *pgconn.PgError
	if err := pgdb.RunTx(ctx, db, fn); !errors.As(err, &pgErr) || *calls != 1 {
		t.Errorf("foreign key violation: err %v after %d calls, want it returned at once", err, *calls)
	}
}
