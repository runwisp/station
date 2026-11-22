// Package logindex is the port for the index over log archives stored on the
// station. A sketch is built once per archive when it lands, sketches are
// packed into immutable shard blobs, and a search asks a shard (or a staged
// sketch) which runs and which of their blocks may hold a match. The search
// then verifies only those blocks with logquery.Match. bloomshard is the
// default implementation.
//
// An index may return blocks that hold no match, never miss one that does.
package logindex

import (
	"context"
	"io"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/logquery"
)

// Block is one independently decodable piece of an archive (see ParseHeader).
type Block struct {
	Offset    int64 // where the block's raw deflate data starts in the archive
	CompLen   int64 // compressed length; 0 when not Seekable
	RawLen    int64 // decompressed length; 0 when not Seekable
	FirstLine int64 // number of the block's first line; Build fills it
	// Seekable is false for an archive without a block table: its one block
	// runs from Offset to the end of the deflate stream.
	Seekable bool
}

// Sketch is one archive's index data, opaque outside the implementation that
// built it. It is staged in Postgres until packed into a shard.
type Sketch []byte

// Entry is one run's archive in a shard.
type Entry struct {
	RunID    string
	TaskID   string
	RunnerID string
	Started  int64  // unix ms
	Ended    int64  // unix ms
	Key      string // archive object key
	Blocks   []Block
	Sketch   Sketch
}

// Shard is one shard of an org's index as the database records it.
type Shard struct {
	ID      string
	Day     time.Time // the UTC day the runs in it ended
	Key     string    // object key, logobject.IndexKey
	Entries int       // how many runs the blob holds
	Bytes   int64
}

// Filter narrows a search before the index is consulted. Empty slices and
// zero times don't narrow.
type Filter struct {
	TaskIDs   []string
	RunnerIDs []string
	// From and To bound the search in unix ms. A run passes when it overlaps
	// [From, To]: it ended at or after From and started at or before To.
	From, To int64
}

// Admits reports whether e passes the filter.
func (f Filter) Admits(e *Entry) bool {
	return (len(f.TaskIDs) == 0 || slices.Contains(f.TaskIDs, e.TaskID)) &&
		(len(f.RunnerIDs) == 0 || slices.Contains(f.RunnerIDs, e.RunnerID)) &&
		(f.From == 0 || e.Ended >= f.From) &&
		(f.To == 0 || e.Started <= f.To)
}

// Candidate is a run that may hold a match.
type Candidate struct {
	Entry   Entry // without its Sketch
	Matched []int // indexes into Entry.Blocks of the blocks that may hold a match, ascending
}

// ShardSource is a stored shard as Merge reads it.
type ShardSource struct {
	R    io.ReaderAt
	Size int64
}

// Merged is a shard Merge planned. Write writes its Size bytes, reading the
// sources as it goes; Entries is how many entries it holds.
type Merged struct {
	Entries int
	Size    int64
	Write   func(w io.Writer) error
}

// Index builds, packs and probes sketches.
type Index interface {
	// Build makes the sketch of one archive in a single streaming pass with
	// memory bounded per block. archive is the archive's deflate data,
	// positioned just past the gzip header (where ParseHeader leaves its
	// reader), and blocks is what ParseHeader returned. Build fills each
	// block's FirstLine, counting lines as logquery.NewLineScanner splits
	// them.
	Build(ctx context.Context, archive io.Reader, blocks []Block) (Sketch, error)
	// Pack writes entries, sketches included, as one shard in memory: a
	// run's staged entry is a one-entry shard.
	Pack(entries []Entry) ([]byte, error)
	// Merge plans one shard of the entries of shards whose runs keep
	// admits, to merge shards or drop deleted runs from one. It reads the
	// shards piecewise, so memory stays far below their size.
	Merge(ctx context.Context, shards []ShardSource, keep func(runID string) bool) (Merged, error)
	// Candidates returns the entries of a shard that pass f and hold at least
	// one block that may match q, newest first.
	Candidates(shard io.ReaderAt, size int64, q logquery.Query, f Filter) ([]Candidate, error)
}
