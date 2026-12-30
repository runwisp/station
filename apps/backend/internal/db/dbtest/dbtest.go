// Package dbtest gives tests throwaway Postgres schemas. A test package's
// TestMain calls Main, which points the package at RUNWISP_TEST_DATABASE_URL
// (`moon run backend:test` starts a dev Postgres when it is unset); Platform
// and Org then hand each test a fresh migrated schema, dropped on cleanup. A
// fresh schema per test keeps tests apart, so org fixtures can all use the
// one OrgID.
package dbtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/db/migrate"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
)

var dsn string

// OrgID is the org the fixture helpers write rows for.
const OrgID = "test-org"

// Main runs the package's tests against RUNWISP_TEST_DATABASE_URL (a database
// with the C collation, see pgdb.CheckDatabase). Call it from TestMain.
func Main(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dsn = os.Getenv("RUNWISP_TEST_DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "dbtest: set RUNWISP_TEST_DATABASE_URL (moon run backend:test starts a dev Postgres)")
		return 1
	}
	return m.Run()
}

// DSN is the test server's connection string. Main must have run.
func DSN(t testing.TB) string {
	t.Helper()
	if dsn == "" {
		t.Fatal("dbtest: no database; call dbtest.Main from the package's TestMain")
	}
	return dsn
}

// Platform returns a fresh schema migrated to the current platform schema.
func Platform(t testing.TB) *sql.DB {
	t.Helper()
	return Schema(t, migrate.Platform)
}

// Org returns a fresh schema migrated to the current org schema.
func Org(t testing.TB) *sql.DB {
	t.Helper()
	return Schema(t, migrate.Org)
}

// Schema creates an empty schema with a random name, applies apply to it and
// returns a pool scoped to it. The schema is dropped and the pool closed on
// cleanup.
func Schema(t testing.TB, apply func(context.Context, *sql.DB) error) *sql.DB {
	t.Helper()
	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "test_" + hex.EncodeToString(b[:])

	admin, err := pgdb.ScopedDB(DSN(t), "")
	if err != nil {
		t.Fatalf("dbtest: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+name); err != nil {
		t.Fatalf("dbtest: create schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP SCHEMA "+name+" CASCADE")
	})

	db, err := pgdb.ScopedDB(DSN(t), name)
	if err != nil {
		t.Fatalf("dbtest: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if apply != nil {
		if err := apply(t.Context(), db); err != nil {
			t.Fatalf("dbtest: migrate: %v", err)
		}
	}
	return db
}

// Execer is the part of *sql.DB / *sql.Conn / *sql.Tx the fixture helpers use.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// InsertExecution inserts one executions row of OrgID with cols (column ->
// value) for an org-schema test. Postgres enforces the foreign keys and the unique
// (task_id, task_counter), so it first creates the runner and task if they
// are missing and, unless cols sets it, gives the row its task's next
// task_counter. task_id, runner_id, triggered_by and updated_at default to
// "t1", "r1", "m" and 0.
func InsertExecution(t testing.TB, db Execer, cols map[string]any) {
	t.Helper()
	row := map[string]any{"org_id": OrgID, "task_id": "t1", "runner_id": "r1", "triggered_by": "m", "updated_at": int64(0)}
	maps.Copy(row, cols)
	ctx := t.Context()
	EnsureTask(t, db, row["task_id"].(string), row["runner_id"].(string))

	names := slices.Sorted(maps.Keys(row))
	values := make([]string, len(names))
	args := make([]any, len(names))
	for i, n := range names {
		values[i] = "$" + strconv.Itoa(i+1)
		args[i] = row[n]
	}
	if _, ok := row["task_counter"]; !ok {
		names = append(names, "task_counter")
		values = append(values, "(SELECT COALESCE(MAX(task_counter), 0) + 1 FROM executions WHERE org_id = $"+
			strconv.Itoa(slices.Index(names, "org_id")+1)+" AND task_id = $"+
			strconv.Itoa(slices.Index(names, "task_id")+1)+")")
	}
	q := "INSERT INTO executions (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(values, ", ") + ")"
	if _, err := db.ExecContext(ctx, q, args...); err != nil {
		t.Fatalf("dbtest: insert execution %v: %v", row["id"], err)
	}
}

// EnsureTask creates OrgID's runner runnerID and task taskID (named after its
// ID) unless they exist, so org-schema fixtures can satisfy the foreign keys.
func EnsureTask(t testing.TB, db Execer, taskID, runnerID string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO runners (org_id, id, updated_at) VALUES ($1, $2, 0) ON CONFLICT DO NOTHING`, OrgID, runnerID); err != nil {
		t.Fatalf("dbtest: insert runner %s: %v", runnerID, err)
	}
	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO tasks (org_id, id, runner_id, name, updated_at) VALUES ($1, $2, $3, $2, 0) ON CONFLICT DO NOTHING`,
		OrgID, taskID, runnerID); err != nil {
		t.Fatalf("dbtest: insert task %s: %v", taskID, err)
	}
}

// SeedEveryOrgTable writes rows of orgID into every org table: runner r1 with
// token h1 and connection c1, tasks t1 and t2 with a trigger, a change and schedule s1,
// execution e1 of t1 with an event, a notifier, a route, a notification and
// the org's settings.
func SeedEveryOrgTable(t testing.TB, db Execer, orgID string) {
	t.Helper()
	for _, q := range []string{
		`INSERT INTO runners (org_id, id, updated_at) VALUES ($1, 'r1', 0)`,
		`INSERT INTO runner_tokens (org_id, hash, runner_id, hint, created_at, expires_at, token_key) VALUES ($1, 'h1', 'r1', 'h', 0, 0, 'k')`,
		`INSERT INTO runner_connections (org_id, id, runner_id, connected_at, last_heartbeat) VALUES ($1, 'c1', 'r1', 0, 0)`,
		`INSERT INTO tasks (org_id, id, runner_id, name, updated_at) VALUES ($1, 't1', 'r1', 't1', 0)`,
		`INSERT INTO tasks (org_id, id, runner_id, name, updated_at) VALUES ($1, 't2', 'r1', 't2', 0)`,
		`INSERT INTO task_triggers (org_id, source_task_id, target_task_id) VALUES ($1, 't1', 't2')`,
		`INSERT INTO task_changes (org_id, task_id, id, at, action, fields, secrets_set, secrets_removed, before, after)
		 VALUES ($1, 't1', 'tc1', 0, 'update', '[]', '[]', '[]', '{}', '{}')`,
		`INSERT INTO schedules (org_id, id, task_id, cron, timezone, updated_at) VALUES ($1, 's1', 't1', '* * * * *', 'UTC', 0)`,
		`INSERT INTO executions (org_id, id, task_id, runner_id, status, triggered_by, updated_at, task_counter)
		 VALUES ($1, 'e1', 't1', 'r1', 'ok', 'm', 0, 1)`,
		`INSERT INTO execution_events (org_id, id, execution_id, ts, kind) VALUES ($1, 'ev1', 'e1', 0, 'k')`,
		`INSERT INTO execution_usage (org_id, execution_id, chunk, start_at, data) VALUES ($1, 'e1', 0, 0, '')`,
		`INSERT INTO usage_daemons (org_id, runner_id, fingerprint, rolled_until) VALUES ($1, 'r1', 'f1', 0)`,
		`INSERT INTO usage_minutes (org_id, runner_id, fingerprint, start_at, data) VALUES ($1, 'r1', 'f1', 0, '')`,
		`INSERT INTO usage_totals (org_id, runner_id, fingerprint, bucket_hours, start_at, data) VALUES ($1, 'r1', 'f1', 1, 0, '')`,
		`INSERT INTO notifiers (org_id, id, type, created_at, updated_at) VALUES ($1, 'n1', 'webhook', 0, 0)`,
		`INSERT INTO notification_routes (org_id, id, created_at, updated_at) VALUES ($1, 'nr1', 0, 0)`,
		`INSERT INTO notification_mutes (org_id, target_kind, target_id, created_at) VALUES ($1, 'task', 't1', 0)`,
		`INSERT INTO notifications (org_id, id, fingerprint, kind, severity, title, created_at, last_occurred_at)
		 VALUES ($1, 'no1', 'f', 'k', 'info', 't', 0, 0)`,
		`INSERT INTO notification_reads (org_id, user_id, notification_id, read_at) VALUES ($1, 'u1', 'no1', 0)`,
		`INSERT INTO org_settings (org_id) VALUES ($1)`,
		`INSERT INTO audit_events (org_id, id, at, actor_kind, action) VALUES ($1, 'a1', 0, 'system', 'a')`,
		`INSERT INTO log_index_shards (org_id, id, bucket_day, key, entries, bytes) VALUES ($1, 'x1', '2026-01-01', 'k', 1, 1)`,
		`INSERT INTO log_index_entries (org_id, execution_id, bucket_day, shard_id) VALUES ($1, 'e1', '2026-01-01', 'x1')`,
		`INSERT INTO checkins (org_id, name, created_at, updated_at) VALUES ($1, 'c1', 0, 0)`,
		`INSERT INTO checkin_hosts (org_id, checkin, host, first_ping_at, last_ping_at) VALUES ($1, 'c1', 'h1', 0, 0)`,
		`INSERT INTO checkin_pings (org_id, checkin, host, at, exit_code) VALUES ($1, 'c1', 'h1', 0, 0)`,
	} {
		if _, err := db.ExecContext(t.Context(), q, orgID); err != nil {
			t.Fatalf("dbtest: seed %s: %v", q, err)
		}
	}
}
