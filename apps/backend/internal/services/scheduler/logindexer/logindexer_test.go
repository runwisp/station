package logindexer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logindex/bloomshard"
	"github.com/runwisp/station-backend/internal/logindex/logindextest"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

const org = dbtest.OrgID

// day is the UTC day the tests' runs end on.
var day = time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)

type memStore struct {
	mu    sync.Mutex
	blobs map[string][]byte
}

func (s *memStore) OpenKey(_ context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (s *memStore) OpenRange(_ context.Context, key string, off, n int64) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.blobs[key]
	if !ok || off+n > int64(len(b)) {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b[off : off+n])), nil
}

func (s *memStore) Put(_ context.Context, key string, r io.Reader, _ int64) error {
	b, err := io.ReadAll(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blobs[key] = b
	return err
}

func (s *memStore) DeleteBatch(_ context.Context, keys []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		delete(s.blobs, k)
	}
	return nil
}

// shardKeys returns the stored index shard keys, sorted.
func (s *memStore) shardKeys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for k := range s.blobs {
		if strings.Contains(k, "/index/") {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	return keys
}

type dbRepos struct{ db core.OrgDB }

func (r dbRepos) Open(_ context.Context, orgID string) (Repo, func(), error) {
	return orgrepo.New(r.db, orgID, nil), func() {}, nil
}

type gateFunc func(orgID string) bool

func (g gateFunc) Allowed(_ context.Context, orgID string) (bool, error) { return g(orgID), nil }

type orgList []string

func (o orgList) ListActiveOrganizationIDs(context.Context) ([]string, error) { return o, nil }

type env struct {
	t     *testing.T
	db    core.OrgDB
	repo  *orgrepo.Repo
	store *memStore
	clock *timex.FakeClock
	x     *Indexer
}

func newEnv(t *testing.T, gate gateFunc) *env {
	db := dbtest.Org(t)
	e := &env{t: t, db: db, repo: orgrepo.New(db, org, nil), store: &memStore{blobs: map[string][]byte{}}, clock: timex.NewFakeAt(day.Add(12 * time.Hour))}
	d := Deps{Repos: dbRepos{db}, Store: e.store, Index: &bloomshard.Index{}, Orgs: orgList{org}, Clock: e.clock}
	if gate != nil {
		d.Gate = gate
	}
	e.x = New(d)
	return e
}

// attach records a run that ended at ended with log text, and attaches its
// archive, which inserts its index row; the build is not queued.
func (e *env) attach(id string, ended time.Time, text string) {
	e.t.Helper()
	dbtest.InsertExecution(e.t, e.db, map[string]any{
		"id": id, "task_id": "t1", "status": "ok",
		"started_at": ended.Add(-time.Minute).UnixMilli(), "finished_at": ended.UnixMilli(),
	})
	key := logobject.LogObjectKey(org, id, ended)
	arc := logindextest.Gzip([]byte(text), 1<<20)
	e.store.blobs[key] = arc
	if rows, err := e.repo.AttachExecutionLogArchive(e.t.Context(), id, key, int64(len(arc)), domain.TerminalReport{}, ended); err != nil || rows != 1 {
		e.t.Fatalf("attach %s: rows=%d err=%v", id, rows, err)
	}
}

// land attaches a run's archive and runs the build ArchiveLanded queues.
func (e *env) land(id string, ended time.Time, text string) {
	e.t.Helper()
	e.attach(id, ended, text)
	e.x.ArchiveLanded(org, id)
	e.drain()
}

// drain runs queued jobs until none is left.
func (e *env) drain() {
	for len(e.x.jobs) > 0 {
		e.x.do(e.t.Context(), <-e.x.jobs)
	}
}

func (e *env) staged() int {
	e.t.Helper()
	days, err := e.repo.StagedLogIndexDays(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	n := 0
	for _, c := range days {
		n += c
	}
	return n
}

func (e *env) shards(d time.Time) []logindex.Shard {
	e.t.Helper()
	s, err := e.repo.LogIndexShardsOfDay(e.t.Context(), d)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

// candidates returns the runs of a stored shard that may match q.
func (e *env) candidates(s logindex.Shard, q string) []string {
	e.t.Helper()
	pq, err := logquery.Parse(q, false)
	if err != nil {
		e.t.Fatal(err)
	}
	b := e.store.blobs[s.Key]
	got, err := (&bloomshard.Index{}).Candidates(bytes.NewReader(b), int64(len(b)), pq, logindex.Filter{})
	if err != nil {
		e.t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, c.Entry.RunID)
	}
	slices.Sort(ids)
	return ids
}

func setPackAt(t *testing.T, n int) {
	old := packAt
	packAt = n
	t.Cleanup(func() { packAt = old })
}

func TestRefusedGateStagesNothing(t *testing.T) {
	e := newEnv(t, func(string) bool { return false })
	e.land("e1", day.Add(time.Hour), "hello world\n")
	if pending, _ := e.repo.ListPendingLogIndexEntries(t.Context(), 10); len(pending) != 0 || e.staged() != 0 {
		t.Fatalf("refused org kept %v pending and %d staged; want its row dropped", pending, e.staged())
	}
	if keys := e.store.shardKeys(); len(keys) != 0 {
		t.Fatalf("refused org got shards %v", keys)
	}
}

// A scan (Load, Check) of a refused org neither builds nor drops its rows.
func TestRefusedGateScansNothing(t *testing.T) {
	e := newEnv(t, func(string) bool { return false })
	e.attach("e1", day.Add(time.Hour), "hello world\n")
	if err := e.x.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if pending, _ := e.repo.ListPendingLogIndexEntries(t.Context(), 10); len(pending) != 1 || e.staged() != 0 {
		t.Fatalf("scan of a refused org left %v pending and %d staged; want its row untouched", pending, e.staged())
	}
}

func TestPacksAtThreshold(t *testing.T) {
	setPackAt(t, 3)
	e := newEnv(t, nil)
	words := []string{"alpha", "bravo", "charlie"}
	for i, w := range words[:2] {
		e.land(fmt.Sprintf("e%d", i+1), day.Add(time.Hour), "run says "+w+"\n")
	}
	if e.staged() != 2 || len(e.shards(day)) != 0 {
		t.Fatalf("below the threshold: %d staged, %d shards; want 2 and none", e.staged(), len(e.shards(day)))
	}
	e.land("e3", day.Add(time.Hour), "run says "+words[2]+"\n")
	shards := e.shards(day)
	if e.staged() != 0 || len(shards) != 1 || shards[0].Entries != 3 {
		t.Fatalf("at the threshold: %d staged, shards %+v; want one shard of 3", e.staged(), shards)
	}
	if got := e.candidates(shards[0], "bravo"); !slices.Equal(got, []string{"e2"}) {
		t.Fatalf("bravo candidates = %v, want e2", got)
	}
}

// The first sketch of a new day packs what the finished day left staged,
// and the finished day's shards are merged into one.
func TestMergesFinishedDay(t *testing.T) {
	setPackAt(t, 2)
	e := newEnv(t, nil)
	for i := 1; i <= 3; i++ {
		e.land(fmt.Sprintf("e%d", i), day.Add(time.Hour), fmt.Sprintf("run %d\n", i))
	}
	if e.staged() != 1 || len(e.shards(day)) != 1 {
		t.Fatalf("day so far: %d staged, %d shards; want 1 and 1", e.staged(), len(e.shards(day)))
	}
	e.clock.Advance(12*time.Hour + time.Minute)
	e.land("e4", day.AddDate(0, 0, 1), "next day\n")
	shards := e.shards(day)
	if len(shards) != 1 || shards[0].Entries != 3 {
		t.Fatalf("finished day shards = %+v, want one of 3", shards)
	}
	if keys := e.store.shardKeys(); !slices.Equal(keys, []string{shards[0].Key}) {
		t.Fatalf("stored shards %v, want only the merged %s", keys, shards[0].Key)
	}
	if e.staged() != 1 {
		t.Fatalf("%d staged, want the new day's run", e.staged())
	}
}

// Load re-queues the runs a restart left pending; a full queue is recovered
// by a scan of the org once it drains.
func TestLoadRequeuesPending(t *testing.T) {
	e := newEnv(t, nil)
	e.attach("e1", day.Add(time.Hour), "one\n")
	e.attach("e2", day.Add(time.Hour), "two\n")
	if err := e.x.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if e.staged() != 2 {
		t.Fatalf("%d staged after Load, want both", e.staged())
	}

	for range queueSize + 1 {
		e.x.enqueue(job{org: "other", exec: "x"})
	}
	for len(e.x.jobs) > 0 {
		<-e.x.jobs
	}
	e.x.drained()
	if j := <-e.x.jobs; j.org != "other" || j.exec != "" {
		t.Fatalf("after the drain queued %+v, want a scan of the overflowed org", j)
	}
}

// A shard is repacked once the rows still naming it, which cascade with
// their runs however they are deleted, are down to three quarters of it, on
// a scan: the one a purge asks for (Check), or the boot's (Load). A
// landing's pass doesn't count every shard's rows.
func TestRepackDropsDeletedRuns(t *testing.T) {
	setPackAt(t, 4)
	e := newEnv(t, nil)
	words := []string{"alpha", "bravo", "charlie", "delta"}
	for i, w := range words {
		e.land(fmt.Sprintf("e%d", i+1), day.Add(time.Hour), "run says "+w+"\n")
	}
	old := e.shards(day)
	if len(old) != 1 {
		t.Fatalf("shards = %+v, want one", old)
	}
	deleteRun := func(id string) {
		t.Helper()
		if _, err := e.db.ExecContext(t.Context(), `DELETE FROM executions WHERE org_id = $1 AND id = $2`, org, id); err != nil {
			t.Fatal(err)
		}
	}
	e.x.Check(org)
	e.drain()
	if s := e.shards(day); len(s) != 1 || s[0].ID != old[0].ID {
		t.Fatalf("a shard with every run live was rewritten: %+v", s)
	}

	// The worker's purge: delete the run, then ask for a pass.
	deleteRun("e1")
	e.x.Check(org)
	e.drain()
	shards := e.shards(day)
	if len(shards) != 1 || shards[0].ID == old[0].ID || shards[0].Entries != 3 {
		t.Fatalf("after the repack shards = %+v, want a new one of 3", shards)
	}
	if _, ok := e.store.blobs[old[0].Key]; ok {
		t.Fatal("old shard blob kept")
	}
	if got := e.candidates(shards[0], "alpha"); len(got) != 0 {
		t.Fatalf("purged run still a candidate: %v", got)
	}
	if got := e.candidates(shards[0], "bravo"); !slices.Equal(got, []string{"e2"}) {
		t.Fatalf("bravo candidates = %v, want e2", got)
	}

	// A delete nobody reports (a runner or task deleted through the api) is
	// left to the next scan, not the next landing.
	deleteRun("e2")
	e.land("e5", day.Add(2*time.Hour), "run says echo\n")
	if s := e.shards(day); len(s) != 1 || s[0].Entries != 3 {
		t.Fatalf("after the landing shards = %+v, want the one of 3", s)
	}
	if err := e.x.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if s := e.shards(day); len(s) != 1 || s[0].Entries != 2 {
		t.Fatalf("after the scan shards = %+v, want one of 2", s)
	}
}

// The current day keeps at most maxOpenShards shards: at that many, the
// smallest are merged, and what they match is still found.
func TestBoundsTodaysShards(t *testing.T) {
	setPackAt(t, 2)
	e := newEnv(t, nil)
	for i := range 2 * maxOpenShards {
		e.land(fmt.Sprintf("e%02d", i), day.Add(time.Hour), fmt.Sprintf("run %d says word%d\n", i, i))
		if n := len(e.shards(day)); n >= maxOpenShards {
			t.Fatalf("after %d landings today has %d shards, want under %d", i+1, n, maxOpenShards)
		}
	}
	found := 0
	for _, s := range e.shards(day) {
		found += len(e.candidates(s, "word3"))
	}
	if found != 1 {
		t.Fatalf("word3 found in %d shards, want 1", found)
	}
	if keys := e.store.shardKeys(); len(keys) != len(e.shards(day)) {
		t.Fatalf("stored %d shard blobs for %d shards", len(keys), len(e.shards(day)))
	}
}

// A pass asked for while one of the same org runs is folded into it: one
// more round, with the repack check if either asked for it.
func TestPassFolds(t *testing.T) {
	e := newEnv(t, nil)
	e.x.passing[org] = &passState{}
	if err := e.x.passOnce(t.Context(), e.repo, org, true); err != nil {
		t.Fatal(err)
	}
	if st := e.x.passing[org]; !st.again || !st.repack {
		t.Fatalf("pass state = %+v, want another round with the repack check", st)
	}
	delete(e.x.passing, org)
	if err := e.x.passOnce(t.Context(), e.repo, org, false); err != nil || len(e.x.passing) != 0 {
		t.Fatalf("pass = %v, passing %v; want it run and cleared", err, e.x.passing)
	}
}

// An entry too big to stage is stored as its own shard right away.
func TestBigEntryGetsItsOwnShard(t *testing.T) {
	e := newEnv(t, nil)
	raw := make([]byte, 3<<20)
	_, _ = rand.Read(raw)
	text := base32.StdEncoding.EncodeToString(raw)
	var b strings.Builder
	for i := 0; i+8 <= len(text) && b.Len() < 3<<20; i += 8 {
		b.WriteString(text[i : i+8])
		if i/8%10 == 9 {
			b.WriteByte('\n')
		} else {
			b.WriteByte(' ')
		}
	}
	e.land("big", day.Add(time.Hour), b.String())
	shards := e.shards(day)
	if e.staged() != 0 || len(shards) != 1 || shards[0].Entries != 1 || shards[0].Bytes <= maxStaged {
		t.Fatalf("%d staged, shards %+v; want one shard over %d bytes", e.staged(), shards, maxStaged)
	}
}
