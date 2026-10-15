package orgrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// parallel runs fn n times at once and returns each call's error.
func parallel(n int, fn func(i int) error) []error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Go(func() {
			<-start
			errs[i] = fn(i)
		})
	}
	close(start)
	wg.Wait()
	return errs
}

// Concurrent inserts for one task get unique, gap-free counters.
func TestInsertExecutionPending_ConcurrentCounters(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "t1", "r1")

	const n = 16
	for i, err := range parallel(n, func(i int) error {
		_, err := r.InsertExecutionPending(ctx, pendingExec(fmt.Sprintf("e%02d", i), "t1", nil))
		return err
	}) {
		if err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	rows, err := r.db.QueryContext(ctx, `SELECT task_counter FROM executions WHERE task_id = 't1'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var c int
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		got = append(got, c)
	}
	sort.Ints(got)
	for i, c := range got {
		if c != i+1 {
			t.Fatalf("counters = %v, want 1..%d", got, n)
		}
	}
	if len(got) != n {
		t.Fatalf("got %d rows, want %d", len(got), n)
	}
}

// The check-then-insert in a RunInTx closure holds up under concurrency:
// SERIALIZABLE aborts the losers, the retry sees the winner's row, and each
// loser reports the name as taken.
func TestRunInTx_ConcurrentCheckThenInsert(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "seed", "r1")
	errTaken := errors.New("name taken")

	const n = 8
	ok := 0
	for _, err := range parallel(n, func(i int) error {
		return r.RunInTx(ctx, func(tx *Repo) error {
			if _, err := tx.GetTaskByRunnerName(ctx, "r1", "deploy"); err == nil {
				return errTaken
			} else if !errors.Is(err, core.ErrNotFound) {
				return err
			}
			_, err := tx.InsertTask(ctx, domain.Task{
				ID: fmt.Sprintf("t%d", i), RunnerID: "r1", Name: "deploy", Script: json.RawMessage(`"true"`),
				UpdatedAt: time.UnixMilli(1000),
			})
			return err
		})
	}) {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, errTaken):
			t.Errorf("err = %v, want nil or errTaken", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d inserts succeeded, want 1", ok)
	}
}
