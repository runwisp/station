package orgrepo

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
)

// A run's index row follows its archive through every state: inserted with
// the archive (not a chunk prefix), staged once, packed under a claim that a
// second pass loses, rewritten into another shard, and gone with the run,
// which leaves its shard due a repack.
func TestLogIndexLifecycle(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	now := time.UnixMilli(5_000)
	day := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	for _, id := range []string{"e1", "e2", "e3"} {
		dbtest.InsertExecution(t, r.db, map[string]any{
			"id": id, "task_id": "t-" + id, "status": "ok", "started_at": int64(1_000), "finished_at": int64(2_000),
		})
	}
	attach := func(id, path string) {
		t.Helper()
		if rows, err := r.AttachExecutionLogArchive(ctx, id, path, 1, domain.TerminalReport{}, now); err != nil || rows != 1 {
			t.Fatalf("attach %s rows=%d err=%v", id, rows, err)
		}
	}
	attach("e1", "org/2026-11/e1.log.gz")
	attach("e2", "org/chunks/e2/")
	attach("e3", "org/2026-11/e3.log.gz")

	pending, err := r.ListPendingLogIndexEntries(ctx, 10)
	if err != nil || !slices.Equal(pending, []string{"e1", "e3"}) {
		t.Fatalf("pending = %v, %v; want the two archives", pending, err)
	}
	e, err := r.PendingLogIndexEntry(ctx, "e1")
	if err != nil || e.TaskID != "t-e1" || e.Started != 1_000 || e.Ended != 2_000 || e.Key != "org/2026-11/e1.log.gz" {
		t.Fatalf("pending entry = %+v, %v", e, err)
	}

	if ok, err := r.StageLogIndexEntry(ctx, "e1", day, []byte("one")); err != nil || !ok {
		t.Fatalf("stage = %v, %v", ok, err)
	}
	if ok, err := r.StageLogIndexEntry(ctx, "e1", day, []byte("again")); err != nil || ok {
		t.Fatalf("second stage = %v, %v; want false", ok, err)
	}
	if days, err := r.StagedLogIndexDays(ctx); err != nil || len(days) != 1 || days[day] != 1 {
		t.Fatalf("staged days = %v, %v", days, err)
	}
	if _, staged, err := r.LogIndexForSearch(ctx, day, day); err != nil || len(staged) != 1 || string(staged[0]) != "one" {
		t.Fatalf("staged for search = %q, %v", staged, err)
	}
	if _, staged, _ := r.LogIndexForSearch(ctx, day.AddDate(0, 0, 1), day.AddDate(0, 0, 1)); len(staged) != 0 {
		t.Fatalf("another day's search read %q", staged)
	}

	sh1 := logindex.Shard{ID: "sh1", Day: day, Key: "k1", Entries: 1, Bytes: 10}
	if ok, err := r.AddLogIndexShard(ctx, sh1, []string{"e1"}); err != nil || !ok {
		t.Fatalf("pack = %v, %v", ok, err)
	}
	if ok, err := r.AddLogIndexShard(ctx, logindex.Shard{ID: "lost", Day: day, Key: "k", Entries: 1}, []string{"e1"}); err != nil || ok {
		t.Fatalf("second pack = %v, %v; want a lost claim", ok, err)
	}
	// A pending run's entry too big to stage goes straight into its shard.
	if ok, err := r.AddLogIndexShard(ctx, logindex.Shard{ID: "sh2", Day: day, Key: "k2", Entries: 1, Bytes: 20}, []string{"e3"}); err != nil || !ok {
		t.Fatalf("pack pending = %v, %v", ok, err)
	}
	shards, staged, err := r.LogIndexForSearch(ctx, day, day)
	if err != nil || len(shards) != 2 || len(staged) != 0 {
		t.Fatalf("search reads %v and %d staged, %v; want sh1, sh2 and none staged", shards, len(staged), err)
	}
	if days, err := r.LogIndexDaysToMerge(ctx, day.AddDate(0, 0, 1)); err != nil || len(days) != 1 || !days[0].Equal(day) {
		t.Fatalf("days to merge = %v, %v", days, err)
	}

	sh3 := logindex.Shard{ID: "sh3", Day: day, Key: "k3", Entries: 2, Bytes: 25}
	if ok, err := r.ReplaceLogIndexShards(ctx, []string{"sh1", "sh2"}, &sh3); err != nil || !ok {
		t.Fatalf("replace = %v, %v", ok, err)
	}
	if ok, err := r.ReplaceLogIndexShards(ctx, []string{"sh1"}, nil); err != nil || ok {
		t.Fatalf("replace of a gone shard = %v, %v; want false", ok, err)
	}
	if live, err := r.LiveLogIndexEntries(ctx, []string{"sh3"}); err != nil || !slices.Equal(slices.Sorted(slices.Values(live)), []string{"e1", "e3"}) {
		t.Fatalf("live in sh3 = %v, %v", live, err)
	}

	if rp, err := r.LogIndexShardsToRepack(ctx); err != nil || len(rp) != 0 {
		t.Fatalf("to repack with every entry live = %+v, %v; want none", rp, err)
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM executions WHERE org_id = $1 AND id = 'e1'`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	if live, _ := r.LiveLogIndexEntries(ctx, []string{"sh3"}); !slices.Equal(live, []string{"e3"}) {
		t.Fatalf("live after the delete = %v; want the row cascaded away", live)
	}
	if rp, err := r.LogIndexShardsToRepack(ctx); err != nil || len(rp) != 1 || rp[0].ID != "sh3" {
		t.Fatalf("to repack with half of sh3 live = %+v, %v; want sh3", rp, err)
	}
}

// Every statement that attaches an archive to a run inserts the run's index
// row with it: the winning terminal write and a lost-run correction as well
// as the late attach. A chunk prefix, or no path, inserts none.
func TestEveryArchiveAttachMarksTheIndex(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	now := time.UnixMilli(5_000)
	insert := func(id, status string, extra map[string]any) {
		t.Helper()
		row := map[string]any{"id": id, "task_id": "t1", "status": status}
		for k, v := range extra {
			row[k] = v
		}
		dbtest.InsertExecution(t, r.db, row)
	}
	path := func(id string) *string { p := "org/2026-11/" + id + ".log.gz"; return &p }
	prefix := "org/chunks/e2/"
	lost := map[string]any{"end_reason": string(domain.EndReasonConnectionLost)}
	insert("e1", "running", nil)
	insert("e2", "running", map[string]any{"log_path": prefix})
	insert("e3", "running", nil)
	insert("e4", "crashed", lost)
	insert("e5", "crashed", lost)

	end := func(id string, logPath *string) {
		t.Helper()
		if rows, err := r.MarkExecutionTerminalIfActive(ctx, id, domain.ExecutionStatusOK, &now, nil, nil, logPath, nil, domain.TerminalReport{}, now); err != nil || rows != 1 {
			t.Fatalf("end %s rows=%d err=%v", id, rows, err)
		}
	}
	end("e1", path("e1"))
	end("e2", nil) // keeps its chunk prefix
	end("e3", nil)
	if rows, err := r.MarkExecutionTerminalIfActive(ctx, "e1", domain.ExecutionStatusOK, &now, nil, nil, path("e1"), nil, domain.TerminalReport{}, now); err != nil || rows != 0 {
		t.Fatalf("second end rows=%d err=%v; want the guard to lose", rows, err)
	}
	correct := func(id string, logPath *string) {
		t.Helper()
		if rows, err := r.CorrectLostExecution(ctx, id, domain.ExecutionStatusOK, &now, nil, nil, logPath, nil, domain.TerminalReport{}, now); err != nil || rows != 1 {
			t.Fatalf("correct %s rows=%d err=%v", id, rows, err)
		}
	}
	correct("e4", path("e4"))
	correct("e5", nil)

	pending, err := r.ListPendingLogIndexEntries(ctx, 10)
	if err != nil || !slices.Equal(pending, []string{"e1", "e4"}) {
		t.Fatalf("pending = %v, %v; want the archives of e1 and e4", pending, err)
	}
}

// A service instance's runs, which their daemon starts on its own, reach the
// index like any run: each run (a restart is a new one) gets its index row
// when its archive is attached, its pending entry names the service, and the
// search resolves it to the service for the permission check.
func TestServiceRunArchiveMarksTheIndex(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "svc", "r1")
	if _, err := r.db.ExecContext(ctx, `UPDATE tasks SET kind = 'service' WHERE org_id = $1 AND id = 'svc'`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	conn, instance := "c1", 0
	now := time.UnixMilli(9_000)
	record := func(id string, started int64) {
		t.Helper()
		ok, err := r.InsertServiceExecution(ctx, domain.Execution{ID: id, TaskID: "svc", RunnerID: "r1",
			RunnerConnectionID: &conn, ServiceInstance: &instance, CreatedAt: time.UnixMilli(started)})
		if err != nil || !ok {
			t.Fatalf("record %s = %v, %v", id, ok, err)
		}
	}
	end := func(id string, logPath *string) {
		t.Helper()
		if rows, err := r.MarkExecutionTerminalIfActive(ctx, id, domain.ExecutionStatusErr, &now, nil, nil, logPath, nil, domain.TerminalReport{}, now); err != nil || rows != 1 {
			t.Fatalf("end %s rows=%d err=%v", id, rows, err)
		}
	}

	// The first run ends, then its archive lands with the second terminal
	// frame; the restart's run reports its archive with its end.
	record("s1", 1_000)
	end("s1", nil)
	if pending, _ := r.ListPendingLogIndexEntries(ctx, 10); len(pending) != 0 {
		t.Fatalf("pending before the archive = %v", pending)
	}
	if rows, err := r.AttachExecutionLogArchive(ctx, "s1", "org/2026-11/s1.log.gz", 1, domain.TerminalReport{}, now); err != nil || rows != 1 {
		t.Fatalf("attach rows=%d err=%v", rows, err)
	}
	record("s2", 5_000)
	p := "org/2026-11/s2.log.gz"
	end("s2", &p)

	pending, err := r.ListPendingLogIndexEntries(ctx, 10)
	if err != nil || !slices.Equal(pending, []string{"s1", "s2"}) {
		t.Fatalf("pending = %v, %v; want both runs", pending, err)
	}
	e, err := r.PendingLogIndexEntry(ctx, "s1")
	if err != nil || e.TaskID != "svc" || e.RunnerID != "r1" || e.Started != 1_000 || e.Ended != 9_000 || e.Key != "org/2026-11/s1.log.gz" {
		t.Fatalf("pending entry = %+v, %v", e, err)
	}
	runs, err := r.RunTasks(ctx, []string{"s1", "s2"})
	same := func(rt domain.RunTask) bool { return rt.TaskID == "svc" && rt.TaskName == "svc" && rt.RunnerID == "r1" }
	if err != nil || len(runs) != 2 || !same(runs["s1"]) || !same(runs["s2"]) {
		t.Fatalf("RunTasks = %+v, %v; want both runs of svc", runs, err)
	}
}
