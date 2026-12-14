package providers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runwisp/station-backend/internal/platform/pgdb"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// drive advances clock until done reports, so the retry loop's timers fire
// however its goroutine is scheduled.
func drive(t *testing.T, clock *timex.FakeClock, done <-chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-done:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("waitForDatabase never returned")
		}
		clock.Advance(10 * time.Second)
		time.Sleep(time.Millisecond)
	}
}

func TestWaitForDatabaseRetriesUnreachable(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	clock := timex.NewFake()
	calls := 0
	want := &sql.DB{}
	open := func() (*sql.DB, error) {
		calls++
		switch calls {
		case 1:
			return nil, fmt.Errorf("%w: connection refused", pgdb.ErrPing)
		case 2:
			return nil, fmt.Errorf("%w: %w", pgdb.ErrPing, &pgconn.PgError{Code: "28P01"})
		}
		return want, nil
	}
	var got *sql.DB
	var err error
	done := make(chan struct{})
	go func() { got, err = waitForDatabase(context.Background(), clock, logger, open); close(done) }()
	drive(t, clock, done)
	if err != nil || got != want || calls != 3 {
		t.Fatalf("got db=%v err=%v calls=%d, want the third attempt's pool", got, err, calls)
	}
}

func TestWaitForDatabaseFailsFastOnOtherErrors(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	calls := 0
	bad := errors.New("pgdb: parse database URL: nope")
	_, err := waitForDatabase(context.Background(), timex.NewFake(), logger, func() (*sql.DB, error) {
		calls++
		return nil, bad
	})
	if !errors.Is(err, bad) || calls != 1 {
		t.Fatalf("err=%v calls=%d, want the parse error after one attempt", err, calls)
	}
}

func TestWaitForDatabaseStopsWithContext(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := waitForDatabase(ctx, timex.NewFake(), logger, func() (*sql.DB, error) {
		return nil, fmt.Errorf("%w: connection refused", pgdb.ErrPing)
	})
	if !errors.Is(err, pgdb.ErrPing) {
		t.Fatalf("err=%v, want the last ping error", err)
	}
}

func TestPasswordHint(t *testing.T) {
	refused := fmt.Errorf("%w: %w", pgdb.ErrPing, &pgconn.PgError{Code: "28P01", Message: "password authentication failed"})
	if got := passwordHint(refused).Error(); !strings.Contains(got, "keeps the password it was first created with") {
		t.Fatalf("no hint in %q", got)
	}
	other := fmt.Errorf("%w: %w", pgdb.ErrPing, &pgconn.PgError{Code: "3D000"})
	if got := passwordHint(other); got != other {
		t.Fatalf("hint added to an unrelated error: %v", got)
	}
}
