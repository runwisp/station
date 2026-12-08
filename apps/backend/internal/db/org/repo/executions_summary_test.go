package orgrepo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// TestSummarizeExecutionsWindow: outcome counts cover only rows whose ULID id
// falls inside the window, while pending and in-flight rows count at any age.
func TestSummarizeExecutionsWindow(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	now := time.UnixMilli(1_800_000_000_000)
	since := now.Add(-24 * time.Hour)
	old := now.Add(-72 * time.Hour)
	recent := now.Add(-time.Hour)

	for _, id := range []string{"r1", "r2"} {
		if _, err := r.db.ExecContext(ctx, `INSERT INTO runners (org_id, id, updated_at) VALUES ($1, $2, 0)`, dbtest.OrgID, id); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(at time.Time, runner, status string, finishedAt int64, deleted bool) {
		t.Helper()
		id := ulid.MustNew(ulid.Timestamp(at), ulid.DefaultEntropy()).String()
		var deletedAt *int64
		if deleted {
			deletedAt = &finishedAt
		}
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": id, "runner_id": runner, "status": status, "started_at": at.UnixMilli(),
			"finished_at": finishedAt, "created_at": int64(0), "deleted_at": deletedAt,
		})
	}
	// Outside the window: must not move the outcome counts.
	seed(old, "r1", "ok", old.UnixMilli()+500, false)
	seed(old, "r1", "err", old.UnixMilli()+500, false)
	// Old but still live: always counted.
	seed(old, "r1", "pending", 0, false)
	seed(old, "r2", "running", 0, false)
	// Inside the window.
	seed(recent, "r1", "ok", recent.UnixMilli()+2000, false)
	seed(recent, "r2", "timeout", recent.UnixMilli()+3000, false)
	seed(recent, "r1", "stopped", recent.UnixMilli()+100, false)
	seed(recent, "r1", "dispatched", 0, false)
	seed(recent, "r2", "pending", 0, false)
	seed(recent, "r1", "ok", recent.UnixMilli()+9000, true) // soft-deleted

	s, err := r.SummarizeExecutions(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	if s.Total != 5 || s.Succeeded != 1 || s.Failed != 1 || s.Active != 2 || s.Pending != 2 {
		t.Fatalf("summary = total %d ok %d fail %d active %d pending %d; want 5/1/1/2/2",
			s.Total, s.Succeeded, s.Failed, s.Active, s.Pending)
	}
	if s.LastFailureAt == nil || s.LastFailureAt.UnixMilli() != recent.UnixMilli()+3000 {
		t.Fatalf("lastFailureAt = %v, want the in-window timeout", s.LastFailureAt)
	}
	if s.AvgSuccessDurationMs == nil || *s.AvgSuccessDurationMs != 2000 {
		t.Fatalf("avgSuccessDurationMs = %v, want 2000 (in-window run only)", s.AvgSuccessDurationMs)
	}
}

func TestULIDLowerBoundOrdersByTime(t *testing.T) {
	at := time.UnixMilli(1_800_000_000_000)
	bound := ulidLowerBound(at)
	minted := ulid.MustNew(ulid.Timestamp(at), ulid.DefaultEntropy()).String()
	before := ulid.MustNew(ulid.Timestamp(at.Add(-time.Millisecond)), ulid.DefaultEntropy()).String()
	if bound > minted || before >= bound {
		t.Fatalf("bound %s must sit between %s (1ms earlier) and %s (same ms)", bound, before, minted)
	}
	if !strings.HasSuffix(bound, strings.Repeat("0", 16)) {
		t.Fatalf("bound %s must carry zero entropy", bound)
	}
}

// TestCountExecutionsByHour: rows group by the UTC hour of started_at (or
// created_at when unstarted), window-bounded by id, soft-deleted rows out.
func TestCountExecutionsByHour(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	h0 := time.UnixMilli(1_800_000_000_000).UTC().Truncate(time.Hour)
	if _, err := r.db.ExecContext(ctx, `INSERT INTO runners (org_id, id, updated_at) VALUES ($1, 'r1', 0)`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	seed := func(enqueued time.Time, started *int64, status string, deleted bool) {
		t.Helper()
		var deletedAt *int64
		if deleted {
			deletedAt = new(int64)
		}
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": ulid.MustNew(ulid.Timestamp(enqueued), ulid.DefaultEntropy()).String(), "runner_id": "r1",
			"status": status, "started_at": started, "created_at": enqueued.UnixMilli(), "deleted_at": deletedAt,
		})
	}
	ms := func(t time.Time) *int64 { v := t.UnixMilli(); return &v }
	seed(h0.Add(-time.Minute), ms(h0.Add(time.Minute)), "ok", false) // enqueued before the bound: out
	seed(h0.Add(time.Minute), ms(h0.Add(2*time.Minute)), "ok", false)
	seed(h0.Add(time.Minute), ms(h0.Add(59*time.Minute)), "crashed", false)
	seed(h0.Add(time.Minute), ms(h0.Add(3*time.Minute)), "ok", true) // soft-deleted
	seed(h0.Add(50*time.Minute), ms(h0.Add(61*time.Minute)), "err", false)
	seed(h0.Add(62*time.Minute), ms(h0.Add(63*time.Minute)), "stopped", false)
	seed(h0.Add(3*time.Hour), nil, "pending", false) // unstarted: its enqueue hour

	got, err := r.CountExecutionsByHour(ctx, h0)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.ExecutionHour{
		{Start: h0, Succeeded: 1, Failed: 1},
		{Start: h0.Add(time.Hour), Failed: 1, Other: 1},
		{Start: h0.Add(3 * time.Hour), Other: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("hours = %+v, want %+v", got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if !g.Start.Equal(w.Start) || g.Succeeded != w.Succeeded || g.Failed != w.Failed || g.Other != w.Other {
			t.Errorf("hours[%d] = %+v, want %+v", i, g, w)
		}
	}
}
