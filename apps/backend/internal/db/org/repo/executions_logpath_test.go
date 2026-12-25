package orgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// TestStreamedLogPathLifecycle pins the log_path SQL a streamed run relies
// on: the chunk prefix set at dispatch survives a terminal report without an
// archive, the late attach replaces the prefix, and an attached archive is
// never overwritten by another attach. Org log storage round-trips too.
func TestStreamedLogPathLifecycle(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": "e1", "task_id": "task1", "status": "pending", "dispatch_after": int64(0), "created_at": int64(0),
	})
	now := time.UnixMilli(1_000)
	logPath := func() string {
		e, err := r.GetExecutionByID(ctx, "e1")
		if err != nil {
			t.Fatal(err)
		}
		if e.LogPath == nil {
			return ""
		}
		return *e.LogPath
	}
	prefix := "org1/chunks/e1/"
	if _, err := r.MarkExecutionDispatched(ctx, "e1", "c1", nil, nil, now, &prefix, nil, now); err != nil {
		t.Fatal(err)
	}
	if rows, err := r.MarkExecutionTerminalIfActive(ctx, "e1", domain.ExecutionStatusOK, &now, nil, nil, nil, nil, domain.TerminalReport{}, now); err != nil || rows != 1 {
		t.Fatalf("terminal rows=%d err=%v", rows, err)
	}
	if got := logPath(); got != prefix {
		t.Fatalf("log_path after terminal = %q, want the chunk prefix", got)
	}
	if rows, err := r.AttachExecutionLogArchive(ctx, "e1", "org1/2026-01/e1.log.gz", 10, domain.TerminalReport{}, now); err != nil || rows != 1 {
		t.Fatalf("attach rows=%d err=%v", rows, err)
	}
	if rows, err := r.AttachExecutionLogArchive(ctx, "e1", "other.log.gz", 10, domain.TerminalReport{}, now); err != nil || rows != 0 {
		t.Fatalf("second attach rows=%d err=%v, want 0", rows, err)
	}
	if got := logPath(); got != "org1/2026-01/e1.log.gz" {
		t.Errorf("log_path = %q, want the archive", got)
	}

	if mode, err := r.GetOrgLogStorage(ctx); err != nil || mode != "" {
		t.Fatalf("initial org log storage = %q, %v", mode, err)
	}
	for _, want := range []domain.LogStorage{domain.LogStorageRunner, ""} {
		if err := r.SetOrgLogStorage(ctx, want); err != nil {
			t.Fatal(err)
		}
		if got, _ := r.GetOrgLogStorage(ctx); got != want {
			t.Errorf("org log storage = %q, want %q", got, want)
		}
	}
}

// A service run's chunk prefix fills only a NULL log_path on an active
// service run (a repeat finds it set and succeeds), survives the terminal
// report, and the late attach replaces it like a dispatched streamed run's.
func TestStreamServiceExecutionLog(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "svc", "r1")
	conn, instance := "c1", 0
	if ok, err := r.InsertServiceExecution(ctx, domain.Execution{ID: "e1", TaskID: "svc", RunnerID: "r1",
		RunnerConnectionID: &conn, ServiceInstance: &instance, CreatedAt: time.UnixMilli(1000)}); err != nil || !ok {
		t.Fatalf("insert service run = %v, %v", ok, err)
	}
	dbtest.InsertExecution(t, r.db, map[string]any{
		"id": "e2", "task_id": "svc", "status": "running", "dispatch_after": int64(0), "created_at": int64(0),
	})
	prefix := "org1/chunks/e1/"
	for _, c := range []struct {
		id, path string
		want     bool
	}{
		{"e1", prefix, true},
		{"e1", prefix, true},             // a concurrent request's repeat
		{"e1", "org1/chunks/x/", false},  // never another path
		{"e2", "org1/chunks/e2/", false}, // not a service run
	} {
		if ok, err := r.StreamServiceExecutionLog(ctx, c.id, c.path); err != nil || ok != c.want {
			t.Fatalf("stream %s at %s = %v, %v; want %v", c.id, c.path, ok, err, c.want)
		}
	}
	now := time.UnixMilli(2000)
	if rows, err := r.MarkExecutionTerminalIfActive(ctx, "e1", domain.ExecutionStatusOK, &now, nil, nil, nil, nil, domain.TerminalReport{}, now); err != nil || rows != 1 {
		t.Fatalf("terminal rows=%d err=%v", rows, err)
	}
	if e, _ := r.GetExecutionByID(ctx, "e1"); e.LogPath == nil || *e.LogPath != prefix {
		t.Fatalf("log_path after terminal = %v, want the chunk prefix", e.LogPath)
	}
	if ok, err := r.StreamServiceExecutionLog(ctx, "e1", prefix); err != nil || ok {
		t.Fatalf("stream a finished run = %v, %v; want false", ok, err)
	}
	if rows, err := r.AttachExecutionLogArchive(ctx, "e1", "org1/2026-01/e1.log.gz", 10, domain.TerminalReport{}, now); err != nil || rows != 1 {
		t.Fatalf("attach rows=%d err=%v", rows, err)
	}
}

// Org retention round-trips and shares the settings row with log storage
// without clobbering it.
func TestOrgRetentionRoundTrip(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if v, err := r.GetOrgRetention(ctx); err != nil || v.Runs != nil || v.AuditDays != nil {
		t.Fatalf("initial = %+v, %v", v, err)
	}
	if err := r.SetOrgLogStorage(ctx, domain.LogStorageRunner); err != nil {
		t.Fatal(err)
	}
	runs, days := 5, 0
	if err := r.SetOrgRetention(ctx, domain.OrgRetention{Runs: &runs, AuditDays: &days}); err != nil {
		t.Fatal(err)
	}
	v, err := r.GetOrgRetention(ctx)
	if err != nil || v.Runs == nil || *v.Runs != 5 || v.AuditDays == nil || *v.AuditDays != 0 {
		t.Fatalf("retention = %+v, %v", v, err)
	}
	if mode, _ := r.GetOrgLogStorage(ctx); mode != domain.LogStorageRunner {
		t.Errorf("log storage = %q after setting retention", mode)
	}
}
