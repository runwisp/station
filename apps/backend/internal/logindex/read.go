package logindex

import (
	"context"
	"io"

	"github.com/runwisp/station-backend/internal/logquery"
)

// RangeOpener reads part of a stored object (providers.LogStore OpenRange).
type RangeOpener interface {
	OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error)
}

// ShardCandidates asks a stored shard which of its runs may match q,
// through ranged reads of the parts Index.Candidates needs. A staged entry
// is a one-entry shard already in memory; probe it with Index.Candidates
// over a bytes.Reader.
func ShardCandidates(ctx context.Context, ix Index, store RangeOpener, s Shard, q logquery.Query, f Filter) ([]Candidate, error) {
	return ix.Candidates(rangeReader{ctx: ctx, store: store, key: s.Key}, s.Bytes, q, f)
}

// Source is a stored shard as Index.Merge reads it: through ranged reads.
func Source(ctx context.Context, store RangeOpener, s Shard) ShardSource {
	return ShardSource{R: rangeReader{ctx: ctx, store: store, key: s.Key}, Size: s.Bytes}
}

// rangeReader is an io.ReaderAt over ranged reads of a stored object.
type rangeReader struct {
	ctx   context.Context
	store RangeOpener
	key   string
}

func (r rangeReader) ReadAt(p []byte, off int64) (int, error) {
	rc, err := r.store.OpenRange(r.ctx, r.key, off, int64(len(p)))
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	return io.ReadFull(rc, p)
}
