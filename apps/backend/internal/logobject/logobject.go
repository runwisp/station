// Package logobject holds the log-archive object conventions: the canonical
// object-key layout and the signed-URL TTL formula. Both are pure functions of
// their inputs, so the blob store (internal/platform/fsblob) lays archives out
// under the same key layout the values stored in executions.log_path already
// assume.
//
// Archive layout: {orgId}/{yyyy-mm}/{executionId}.log.gz. The yyyy-mm segment is
// taken from the issuer's clock at issue time (i.e. dispatch time) so a daemon
// dispatched after a long offline backoff still gets a fresh, correctly dated key.
//
// Chunk layout: {orgId}/chunks/{executionId}/{seq:06d}.log.gz. A streamed run
// uploads its output in numbered chunks while it runs; concatenated in key
// order they are the log. While a streamed execution has no archive yet its
// log_path holds the chunk prefix (trailing slash), see IsChunkPrefix.
//
// Index layout: {orgId}/index/{yyyy-mm-dd}/{shardId}.lx. The station writes
// these itself: shards of the log index over the archives of runs that ended
// that UTC day.
package logobject

import (
	"fmt"
	"strings"
	"time"
)

// MaxChunks caps how many chunk URLs one execution is ever issued: ~28h of
// output at the runner's 5s cadence. A longer run keeps only its archive.
const MaxChunks = 20000

// ChunkURLBatch is how many chunk URLs one request hands out (~5 min at 5s).
const ChunkURLBatch = 60

// ChunkPrefix is the key prefix of an execution's log chunks.
func ChunkPrefix(orgID, executionID string) string {
	return fmt.Sprintf("%s/chunks/%s/", orgID, executionID)
}

// ChunkKey is the object key of chunk seq. Zero-padded so key order is upload
// order.
func ChunkKey(orgID, executionID string, seq int) string {
	return fmt.Sprintf("%s%06d.log.gz", ChunkPrefix(orgID, executionID), seq)
}

// IndexKey is the object key of a log index shard of the runs that ended on
// day (UTC).
func IndexKey(orgID string, day time.Time, shardID string) string {
	return fmt.Sprintf("%s/index/%s/%s.lx", orgID, day.UTC().Format(time.DateOnly), shardID)
}

// IsChunkPrefix reports whether a stored log_path names a chunk set (a prefix)
// rather than one archive object.
func IsChunkPrefix(logPath string) bool {
	return strings.HasSuffix(logPath, "/")
}

// PutURLPad is how long a presigned upload URL (archive or chunk) stays
// valid. A daemon asks for URLs when it has something to upload, but a quiet
// run may hold unused chunk targets for hours before its next output.
const PutURLPad = 24 * time.Hour

// LogObjectKey is the canonical object key for an execution's log archive:
// {orgId}/{yyyy-mm}/{executionId}.log.gz. issuedAt selects the yyyy-mm segment.
func LogObjectKey(orgID, executionID string, issuedAt time.Time) string {
	return fmt.Sprintf("%s/%s/%s.log.gz", orgID, issuedAt.UTC().Format("2006-01"), executionID)
}
