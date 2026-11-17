package logindexer

import (
	"bufio"
	"context"
	"errors"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/logindex"
)

// build makes a pending run's sketch and stages its entry, or stores it as
// its own shard when it is too big to stage. A refused org's row is dropped,
// and so is the row of an archive that can't be indexed.
func (x *Indexer) build(ctx context.Context, repo Repo, org, exec string) error {
	if ok, err := x.allowed(ctx, org); err != nil {
		return err // left pending for the next boot or scan
	} else if !ok {
		return repo.DeleteLogIndexEntry(ctx, exec)
	}
	e, err := repo.PendingLogIndexEntry(ctx, exec)
	if errors.Is(err, core.ErrNotFound) {
		return nil // built already, or the run is gone
	}
	if err != nil {
		return err
	}
	if e.Blocks, e.Sketch, err = x.sketch(ctx, e.Key); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// ponytail: any failed build drops the run from the index, so a
		// corrupt archive isn't retried forever; retry transient read errors
		// if a remote store makes them common.
		x.d.Logger.Warn("logindexer: archive not indexed", "orgId", org, "executionId", exec, "err", err)
		return repo.DeleteLogIndexEntry(ctx, exec)
	}
	day := utcDay(time.UnixMilli(e.Ended))
	packed, err := x.d.Index.Pack([]logindex.Entry{e})
	if err != nil {
		return err
	}
	if len(packed) <= maxStaged {
		_, err = repo.StageLogIndexEntry(ctx, exec, day, packed)
		return err
	}
	_, err = x.putShard(ctx, repo, org, day, packed, []string{exec})
	return err
}

// allowed asks the gate whether org is indexed; a nil gate allows every org.
func (x *Indexer) allowed(ctx context.Context, org string) (bool, error) {
	if x.d.Gate == nil {
		return true, nil
	}
	return x.d.Gate.Allowed(ctx, org)
}

// sketch streams an archive once through the index.
func (x *Indexer) sketch(ctx context.Context, key string) ([]logindex.Block, logindex.Sketch, error) {
	rc, err := x.d.Store.OpenKey(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	defer rc.Close()
	r := bufio.NewReaderSize(rc, 256<<10)
	_, blocks, err := logindex.ParseHeader(r)
	if err != nil {
		return nil, nil, err
	}
	sk, err := x.d.Index.Build(ctx, r, blocks)
	return blocks, sk, err
}

// utcDay is the UTC day t falls on, as a midnight.
func utcDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
