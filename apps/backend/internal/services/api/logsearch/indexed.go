package logsearch

// indexed.go is the org-wide search's source over the logs stored on the
// station: the archives the index (internal/logindex) was built over once,
// as each landed. The index names the runs, and the blocks of their
// archives, that may hold a match; only those blocks are read back and
// matched line by line.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/msg"
)

// SourceIndex names the stored-log index as a source.
const SourceIndex = "index"

// StateUnavailable is the index source's state when the per-org feature
// gate refused the org; Code is then CodeLogIndexNotEnabled.
const (
	StateUnavailable       = "unavailable"
	CodeLogIndexNotEnabled = "log_index_not_enabled"
)

// maxVerifyBlocks caps the candidate blocks one search reads back and
// matches; past it the result is truncated. A var so tests can lower it.
var maxVerifyBlocks = 200

const (
	// validateBatch is how many candidate runs one read checks against
	// their rows.
	validateBatch = 100
	// maxHitLineBytes cuts a hit or context line's text, as the daemons cut
	// theirs.
	maxHitLineBytes = 4 << 10
	// maxBlockScanBytes caps the text read from one block. The daemon's
	// blocks are about 4 MiB; an archive without a block table is one block
	// however big, so this bounds it as the stored-log search bounds a log.
	maxBlockScanBytes = 512 << 20
)

// Blobs is the blob store as the index source reads it (providers.LogStore).
type Blobs interface {
	OpenKey(ctx context.Context, key string) (io.ReadCloser, error)
	OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error)
}

// SearchIndex searches the org's stored logs through the index and feeds m:
// its source state, then the hits of the runs the caller may read, newest
// run first. An org the per-org feature gate refuses gets the unavailable
// state, and the other sources go on. It stops once m is full, ctx ends or
// maxVerifyBlocks blocks were read, and reports truncated when candidates
// were left unread. It goes a day at a time, newest first, verifying each
// day's candidates before it reads the next day's shards, so what it reads
// follows the hits it finds rather than the runs in range. It is a Source.
func (s *Service) SearchIndex(ctx context.Context, req Request, m *Merger) (truncated bool) {
	x := &indexSearch{s: s, req: req, m: m}
	if err := x.gate(ctx); errors.Is(err, core.ErrLogIndexNotEnabled) {
		m.Source(SourceEvent{Source: SourceIndex, State: StateUnavailable, Code: CodeLogIndexNotEnabled})
		return false
	} else if err != nil {
		return x.fail(ctx, err)
	}
	x.report(StateSearching)
	if err := x.search(ctx); err != nil {
		return x.fail(ctx, err)
	}
	x.report(StateDone)
	return x.truncated || ctx.Err() != nil
}

// indexSearch is the state of one SearchIndex call, touched only from its
// goroutine.
type indexSearch struct {
	s         *Service
	req       Request
	m         *Merger
	progress  msg.LogGrepProgress
	days      DayProgress
	blocks    int // candidate blocks read so far
	truncated bool
	seen      map[string]bool // candidate runs, as a run packed mid-search is listed twice
	runsHit   int             // runs this page found hits in
	last      *IndexCursor    // the last candidate this page started reading
}

// gate returns core.ErrLogIndexNotEnabled when the org's stored logs are
// not searchable. A nil gate allows every org.
func (x *indexSearch) gate(ctx context.Context) error {
	if x.s.gate == nil {
		return nil
	}
	ok, err := x.s.gate.Allowed(ctx, x.req.OrgID)
	if err != nil {
		return fmt.Errorf("logsearch: log index gate: %w", err)
	}
	if !ok {
		return core.ErrLogIndexNotEnabled
	}
	return nil
}

func (x *indexSearch) report(state string) {
	days := x.days
	x.m.Source(SourceEvent{Source: SourceIndex, State: state, Progress: x.progress, Days: &days})
}

// fail ends the source: done when ctx ended (the caller left, or the cap
// was reached), else an error state.
func (x *indexSearch) fail(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		x.report(StateDone)
		return true
	}
	x.s.logger.Warn("logsearch: search stored logs", "orgId", x.req.OrgID, "err", err)
	days := x.days
	x.m.Source(SourceEvent{Source: SourceIndex, State: StateError, Reason: "the stored logs could not be searched", Progress: x.progress, Days: &days})
	return true
}

// search asks the index which runs in scope may match and verifies them, a
// day at a time, newest first. Runs are filed under the UTC day they ended,
// so a run that started in range is in a day from the range's start through
// today; one day past today covers a runner clock running a little ahead.
// The staged entries, at most a day's worth and already read, are probed up
// front and taken with the day their run ended.
func (x *indexSearch) search(ctx context.Context) error {
	from := time.Unix(0, 0)
	if x.req.Since > 0 {
		from = time.UnixMilli(x.req.Since)
	}
	shards, staged, err := x.s.store.LogIndex(ctx, x.req.OrgID, utcDay(from), utcDay(x.s.clock.Now()).AddDate(0, 0, 1))
	if err != nil {
		return fmt.Errorf("logsearch: log index: %w", err)
	}
	f := logindex.Filter{TaskIDs: x.req.Tasks, RunnerIDs: x.req.Runners, From: x.req.Since, To: x.req.Until}
	type day struct {
		shards []logindex.Shard
		staged []logindex.Candidate
	}
	days := map[int64]*day{}
	dayOf := func(t time.Time) *day {
		k := utcDay(t).Unix()
		if days[k] == nil {
			days[k] = &day{}
		}
		return days[k]
	}
	for _, sh := range shards {
		d := dayOf(sh.Day)
		d.shards = append(d.shards, sh)
	}
	for _, b := range staged {
		cs, err := x.s.index.Candidates(bytes.NewReader(b), int64(len(b)), x.req.Query, f)
		if err != nil {
			return fmt.Errorf("logsearch: probe staged entry: %w", err)
		}
		for _, c := range cs {
			d := dayOf(time.UnixMilli(c.Entry.Ended))
			d.staged = append(d.staged, c)
		}
	}
	order := slices.Sorted(maps.Keys(days))
	slices.Reverse(order)
	if a := x.req.After; a != nil {
		order = slices.DeleteFunc(order, func(k int64) bool { return k > a.Day })
	}
	x.seen = map[string]bool{}
	x.days.Total = len(order)
	x.report(StateSearching)
	for _, k := range order {
		if x.stop(ctx) {
			return nil
		}
		cands := x.dayCandidates(ctx, days[k].shards, days[k].staged, f)
		if ctx.Err() != nil {
			return nil
		}
		if a := x.req.After; a != nil && k == a.Day {
			cands = slices.DeleteFunc(cands, func(c logindex.Candidate) bool { return a.passed(c.Entry) })
		}
		x.progress.RunsTotal += len(cands)
		x.report(StateSearching)
		if err := x.verify(ctx, k, cands); err != nil {
			return err
		}
		x.days.Scanned++
		x.report(StateSearching)
	}
	return nil
}

