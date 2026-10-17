package orgrepo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/db/dbtest"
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
