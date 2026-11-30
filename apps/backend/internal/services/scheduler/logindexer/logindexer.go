// Package logindexer builds and maintains the index over the log archives
// stored on the station (internal/logindex).
//
// When a run's archive lands, the statewriter commits the run's
// log_index_entries row with it and tells the Indexer (ArchiveLanded). The
// Indexer asks the per-org gate, streams the archive once to build its
// sketch, and stages the run's entry in that row: packed as a one-entry
// shard, so a search probes it like any shard. An org's staged entries are
// packed into a shard blob once 1024 are staged for one day, or once their
// day is over; the current day keeps at most maxOpenShards shards, and a
// finished day's shards are merged into one. A packed entry's row outlives
// the packing and cascades with its run on every delete path, so the rows
// naming a shard are its live entries: a scan rewrites a shard down to three
// quarters live without the rest. A purge asks for a scan of its org
// (Check), so retention shrinks the index promptly; other deletes are
// caught by the org's next scan (a purge, or the boot's Load).
//
// The queue is in memory and bounded; the rows are the durable record of
// the work. Load re-queues the runs still pending at boot, and an org whose
// work overflowed the queue is scanned again once it drains: its pending
// runs re-queued and a pass run.
// Shard swaps are claims checked in one transaction (orgrepo), so passes
// that race never lose or double an entry.
//
// ponytail: no backfill; an org enabled later is indexed from its next
// archive on. Add a one-shot re-index over existing archives if asked.
package logindexer

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

const (
	// queueSize bounds the jobs waiting; past it work is recovered by a scan.
	queueSize = 1024
	// workers is how many jobs, so archive builds, run at once.
	workers = 2
	// maxStaged is the largest one-entry shard staged in Postgres; a bigger
	// one is stored as its own shard blob.
	maxStaged = 64 << 10
	// scanBatch is how many pending runs one scan re-queues.
	scanBatch = 256
	// maxOpenShards bounds the shards of the current day, which a search of
	// it reads one by one: every run too big to stage lands as its own
	// shard (about 330 a day at a million runs a month), so at this many
	// the smallest are merged.
	maxOpenShards = 8
)

// packAt is how many entries staged for one day are packed into a shard
// before the day is over. A var so tests can lower it.
var packAt = 1024

// Repo is the per-org log index surface (*orgrepo.Repo).
type Repo interface {
	ListPendingLogIndexEntries(ctx context.Context, limit int) ([]string, error)
	PendingLogIndexEntry(ctx context.Context, executionID string) (logindex.Entry, error)
	StageLogIndexEntry(ctx context.Context, executionID string, day time.Time, staged []byte) (bool, error)
	DeleteLogIndexEntry(ctx context.Context, executionID string) error
	StagedLogIndexDays(ctx context.Context) (map[time.Time]int, error)
	StagedLogIndexEntries(ctx context.Context, day time.Time, limit int) ([]string, [][]byte, error)
	AddLogIndexShard(ctx context.Context, s logindex.Shard, ids []string) (bool, error)
	ReplaceLogIndexShards(ctx context.Context, old []string, s *logindex.Shard) (bool, error)
	LogIndexDaysToMerge(ctx context.Context, before time.Time) ([]time.Time, error)
	LogIndexShardsOfDay(ctx context.Context, day time.Time) ([]logindex.Shard, error)
	LogIndexShardsToRepack(ctx context.Context) ([]logindex.Shard, error)
	LiveLogIndexEntries(ctx context.Context, shardIDs []string) ([]string, error)
}

// RepoFor opens an org's Repo; the closer must be called.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (Repo, func(), error)
}

// Store is the blob store surface the indexer needs (fsblob.Store).
type Store interface {
	OpenKey(ctx context.Context, key string) (io.ReadCloser, error)
	OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error)
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	DeleteBatch(ctx context.Context, keys []string) error
}

// Orgs lists the orgs whose pending runs Load re-queues.
type Orgs interface {
	ListActiveOrganizationIDs(ctx context.Context) ([]string, error)
}

// Deps groups the Indexer's collaborators.
type Deps struct {
	Repos RepoFor
	Store Store
	Index logindex.Index
	// Gate decides which orgs are indexed; nil indexes every org.
	Gate   core.LogIndexGate
	Orgs   Orgs
	Clock  timex.Clock
	Logger *slog.Logger
}

// job is one unit of queued work: build exec's sketch, or without one scan
// the org.
type job struct {
	org  string
	exec string
}

// Indexer queues and runs the index work.
type Indexer struct {
	d    Deps
	jobs chan job
	mu   sync.Mutex
	// overflow holds the orgs whose jobs found the queue full, to scan once
	// it drains. At most one entry per org.
	overflow map[string]struct{}
	// passing holds the orgs a pass is running for. Another pass of the org
	// meanwhile is folded into it (one more round once it ends) rather than
	// racing it to the same packs and merges.
	passing map[string]*passState
}

type passState struct{ again, repack bool }

// New builds an Indexer; Run works its queue.
func New(d Deps) *Indexer {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Clock == nil {
		d.Clock = timex.System()
	}
	return &Indexer{d: d, jobs: make(chan job, queueSize), overflow: map[string]struct{}{}, passing: map[string]*passState{}}
}

// ArchiveLanded queues the build of a run's sketch whose archive and index
// row were just committed (statewriter.Deps.OnArchiveLanded).
func (x *Indexer) ArchiveLanded(orgID, executionID string) {
	x.enqueue(job{org: orgID, exec: executionID})
}

// Check queues a scan of an org whose runs were just deleted, so the pass
// rewrites the shards that lost too many entries (worker.Deps.LogIndexCheck).
func (x *Indexer) Check(orgID string) {
	x.enqueue(job{org: orgID})
}

// Load queues a scan of every active org, so runs a restart left pending
// are built: the queue is rebuilt from the rows, not polled.
func (x *Indexer) Load(ctx context.Context) error {
	orgs, err := x.d.Orgs.ListActiveOrganizationIDs(ctx)
	if err != nil {
		return err
	}
	for _, org := range orgs {
		x.enqueue(job{org: org})
	}
	return nil
}

// enqueue adds j, or marks its org for a scan when the queue is full.
func (x *Indexer) enqueue(j job) {
	select {
	case x.jobs <- j:
	default:
		x.mu.Lock()
		x.overflow[j.org] = struct{}{}
		x.mu.Unlock()
	}
}

// Run works the queue until ctx is done.
func (x *Indexer) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case j := <-x.jobs:
					x.do(ctx, j)
					x.drained()
				}
			}
		})
	}
	wg.Wait()
}

// drained queues a scan of every overflowed org once the queue is empty.
func (x *Indexer) drained() {
	if len(x.jobs) > 0 {
		return
	}
	x.mu.Lock()
	orgs := x.overflow
	x.overflow = map[string]struct{}{}
	x.mu.Unlock()
	for org := range orgs {
		x.enqueue(job{org: org})
	}
}

func (x *Indexer) do(ctx context.Context, j job) {
	repo, closeFn, err := x.d.Repos.Open(ctx, j.org)
	if err != nil {
		x.d.Logger.Warn("logindexer: open org db", "orgId", j.org, "err", err)
		return
	}
	defer closeFn()
	switch {
	case j.exec != "":
		if err = x.build(ctx, repo, j.org, j.exec); err == nil {
			err = x.passOnce(ctx, repo, j.org, false)
		}
	default:
		err = x.scan(ctx, repo, j.org)
	}
	if err != nil && ctx.Err() == nil {
		x.d.Logger.Warn("logindexer: index work failed", "orgId", j.org, "executionId", j.exec, "err", err)
	}
}

// scan re-queues the org's pending runs and runs a pass: everything a
// dropped job would have done. An org the gate refuses is left as it is:
// Load scans every active org, and a refused org's rows go with their runs.
func (x *Indexer) scan(ctx context.Context, repo Repo, org string) error {
	if ok, err := x.allowed(ctx, org); err != nil || !ok {
		return err
	}
	pending, err := repo.ListPendingLogIndexEntries(ctx, scanBatch)
	if err != nil {
		return err
	}
	for _, id := range pending {
		x.enqueue(job{org: org, exec: id})
	}
	if len(pending) == scanBatch {
		// More may wait: scan again once these are through.
		x.mu.Lock()
		x.overflow[org] = struct{}{}
		x.mu.Unlock()
	}
	return x.passOnce(ctx, repo, org, true)
}

// passOnce runs a pass of org, or folds it into the one running: that pass
// runs one more round when it ends, so the work this one was asked for (the
// entry just staged, the runs just deleted) is still done.
func (x *Indexer) passOnce(ctx context.Context, repo Repo, org string, repack bool) error {
	x.mu.Lock()
	if st := x.passing[org]; st != nil {
		st.again, st.repack = true, st.repack || repack
		x.mu.Unlock()
		return nil
	}
	st := &passState{}
	x.passing[org] = st
	x.mu.Unlock()
	for {
		err := x.pass(ctx, repo, org, repack)
		x.mu.Lock()
		if !st.again || err != nil {
			delete(x.passing, org)
			x.mu.Unlock()
			return err
		}
		repack = st.repack
		st.again, st.repack = false, false
		x.mu.Unlock()
	}
}
