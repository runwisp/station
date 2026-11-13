//go:build scale

package orgrepo

// TestLogIndexWriteVolume measures the Postgres write-ahead log one run's
// index row costs over its life: inserted with the archive, staged, packed
// into a shard, then repointed by a merge. Run it alone against the dev
// database; other writers inflate the numbers.
//
//	go test -tags scale -run TestLogIndexWriteVolume -v ./internal/db/org/repo/
//
// LOGINDEX_STAGED_BYTES is the staged entry size (default 1533 B, a short
// run's in the log search scale test).

import (
	"context"
	"crypto/rand"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/logindex"
)

func TestLogIndexWriteVolume(t *testing.T) {
	const runs = 4096
	staged := 1533
	if v, err := strconv.Atoi(os.Getenv("LOGINDEX_STAGED_BYTES")); err == nil && v > 0 {
		staged = v
	}
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	day := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	ids := make([]string, runs)
	for i := range ids {
		ids[i] = ulid.Make().String()
		dbtest.InsertExecution(t, r.db, map[string]any{"id": ids[i], "status": "ok", "started_at": int64(1), "finished_at": int64(2)})
	}
	wal := func() int64 {
		t.Helper()
		var lsn int64
		if err := r.db.QueryRowContext(ctx, `SELECT pg_wal_lsn_diff(pg_current_wal_lsn(), '0/0')::bigint`).Scan(&lsn); err != nil {
			t.Fatal(err)
		}
		return lsn
	}
	step := func(name string, fn func()) {
		t.Helper()
		start := wal()
		fn()
		t.Logf("%-30s %6d B of WAL per run", name, (wal()-start)/runs)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := r.db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}

	step("insert (with the archive)", func() {
		for _, id := range ids {
			exec(`INSERT INTO log_index_entries (org_id, execution_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, dbtest.OrgID, id)
		}
	})
	step("stage the entry", func() {
		b := make([]byte, staged)
		for _, id := range ids {
			_, _ = rand.Read(b) // fingerprints don't compress
			if ok, err := r.StageLogIndexEntry(ctx, id, day, b); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
	})
	var shards []string
	step("pack, 1024 a shard", func() {
		for i := 0; i < runs; i += 1024 {
			s := logindex.Shard{ID: ulid.Make().String(), Day: day, Key: "k", Entries: 1024}
			if ok, err := r.AddLogIndexShard(ctx, s, ids[i:i+1024]); err != nil || !ok {
				t.Fatal(ok, err)
			}
			shards = append(shards, s.ID)
		}
	})
	step("merge (repoint)", func() {
		s := logindex.Shard{ID: ulid.Make().String(), Day: day, Key: "k", Entries: runs}
		if ok, err := r.ReplaceLogIndexShards(ctx, shards, &s); err != nil || !ok {
			t.Fatal(ok, err)
		}
	})
	exec(`REINDEX TABLE log_index_entries`)
	var row, indexes int64
	if err := r.db.QueryRowContext(ctx, `SELECT avg(pg_column_size(e.*))::bigint, pg_indexes_size('log_index_entries') FROM log_index_entries e`).Scan(&row, &indexes); err != nil {
		t.Fatal(err)
	}
	t.Logf("kept once packed: a %d B row and %d B of indexes per run", row, indexes/runs)
}
