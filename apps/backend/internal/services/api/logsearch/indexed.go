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

// dayCandidates asks one day's shards which of their runs may match, and
// returns those with the day's staged candidates, newest run first, each run
// once across the search.
func (x *indexSearch) dayCandidates(ctx context.Context, shards []logindex.Shard, staged []logindex.Candidate, f logindex.Filter) []logindex.Candidate {
	all := staged
	for _, sh := range shards {
		cs, err := logindex.ShardCandidates(ctx, x.s.index, x.s.blobs, sh, x.req.Query, f)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			// A merge or repack that replaced the shard since its row was
			// read deletes its blob; its runs are in a shard this search
			// did not list.
			x.s.logger.Warn("logsearch: read log index shard", "orgId", x.req.OrgID, "shard", sh.ID, "err", err)
			x.truncated = true
			continue
		}
		all = append(all, cs...)
	}
	// The filter keeps the runs that overlap the range, as the daemons do.
	all = slices.DeleteFunc(all, func(c logindex.Candidate) bool {
		dup := x.seen[c.Entry.RunID]
		x.seen[c.Entry.RunID] = true
		return dup
	})
	slices.SortFunc(all, func(a, b logindex.Candidate) int {
		return cmp.Or(cmp.Compare(b.Entry.Started, a.Entry.Started), strings.Compare(b.Entry.RunID, a.Entry.RunID))
	})
	return all
}

// stop reports that the page ends before the next candidate: it has hits
// from pageRuns runs, or it is full. The next page starts after the last
// candidate read; one stopped partway through doesn't get its other blocks
// read, which keeps a run with more candidate blocks than a page may read
// from coming back on every page.
func (x *indexSearch) stop(ctx context.Context) bool {
	if x.runsHit < pageRuns && !x.full(ctx) {
		return false
	}
	x.truncated = true
	if x.last != nil {
		x.m.SetNext(*x.last)
	}
	return true
}

// full reports that the search must stop reading blocks.
func (x *indexSearch) full(ctx context.Context) bool {
	return ctx.Err() != nil || x.m.Full() || x.blocks >= maxVerifyBlocks
}

// verify checks day's candidates against their runs' rows, a batch per
// read, and reads back the candidate blocks of those still there that the
// caller may read.
func (x *indexSearch) verify(ctx context.Context, day int64, cands []logindex.Candidate) error {
	var runs map[string]domain.RunTask
	for i, c := range cands {
		if x.stop(ctx) {
			return nil
		}
		if i%validateBatch == 0 {
			batch := cands[i:min(i+validateBatch, len(cands))]
			ids := make([]string, len(batch))
			for j, b := range batch {
				ids[j] = b.Entry.RunID
			}
			var err error
			if runs, err = x.s.store.RunTasks(ctx, x.req.OrgID, ids); err != nil {
				return fmt.Errorf("logsearch: resolve runs: %w", err)
			}
		}
		x.progress.RunsScanned++
		x.last = &IndexCursor{Day: day, Started: c.Entry.Started, RunID: c.Entry.RunID}
		run, ok := runs[c.Entry.RunID]
		if !ok || !x.admits(run) {
			continue // deleted, or not the caller's to read
		}
		found := false
		for _, bi := range c.Matched {
			if x.full(ctx) {
				x.truncated = true
				break
			}
			x.blocks++
			hits, err := x.grepBlock(ctx, c.Entry, c.Entry.Blocks[bi], run)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				x.s.logger.Warn("logsearch: read stored log block", "orgId", x.req.OrgID, "executionId", c.Entry.RunID, "err", err)
				x.truncated = true
			}
			found = found || len(hits) > 0
			x.m.Hits(SourceIndex, "", hits)
		}
		if found {
			x.runsHit++
		}
		x.report(StateSearching)
	}
	return nil
}

// admits reports whether the request covers run's task and runner. The
// index already filtered on both; this is the check against the row.
func (x *indexSearch) admits(run domain.RunTask) bool {
	return (len(x.req.Tasks) == 0 || slices.Contains(x.req.Tasks, run.TaskID)) &&
		(len(x.req.Runners) == 0 || slices.Contains(x.req.Runners, run.RunnerID))
}

// grepBlock reads one block of a run's archive back and returns its matching
// lines with their context, numbered from the block's first line. It holds
// one of the org's stored-log scan slots while it decompresses.
//
// ponytail: context stops at the block's edges; read the neighbouring
// block's edge lines if a hit at a block boundary needs them.
func (x *indexSearch) grepBlock(ctx context.Context, e logindex.Entry, b logindex.Block, run domain.RunTask) ([]Hit, error) {
	if x.s.slot != nil {
		release, err := x.s.slot(ctx, x.req.OrgID)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	rc, err := x.openBlock(ctx, e.Key, b)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	g := blockGrep{q: x.req.Query, hit: Hit{
		RunID: e.RunID, TaskID: run.TaskID, TaskName: run.TaskName, RunnerID: run.RunnerID,
		TaskCounter: run.TaskCounter, StartedAt: run.StartedAt,
	}}
	sc := logquery.NewLineScanner(logindex.OpenBlock(rc, b))
	budget := int64(maxBlockScanBytes)
	for n := b.FirstLine; sc.Scan(); n++ {
		size := int64(len(sc.Bytes())) + 1
		x.progress.BytesScanned += size
		if budget -= size; budget < 0 || len(g.hits) >= DefaultMaxHits {
			x.truncated = true
			break
		}
		if n%searchCtxEvery == 0 && ctx.Err() != nil {
			return g.end(), ctx.Err()
		}
		g.visit(n, sc.Text())
	}
	return g.end(), sc.Err()
}

// searchCtxEvery is how many lines pass between cancellation checks.
const searchCtxEvery = 4096

// openBlock opens a block's compressed bytes. An archive without a block
// table is one block, from Offset to the end of its deflate stream.
func (x *indexSearch) openBlock(ctx context.Context, key string, b logindex.Block) (io.ReadCloser, error) {
	if b.Seekable {
		return x.s.blobs.OpenRange(ctx, key, b.Offset, b.CompLen)
	}
	rc, err := x.s.blobs.OpenKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if _, err := io.CopyN(io.Discard, rc, b.Offset); err != nil {
		_ = rc.Close()
		return nil, err
	}
	return rc, nil
}

// blockGrep matches a block's lines, giving each hit the HitContext lines
// before and after it as the daemon's log:search does.
type blockGrep struct {
	q      logquery.Query
	hit    Hit           // the run's fields every hit carries
	before []msg.LogLine // the last HitContext lines, oldest first
	open   []Hit         // hits still reading their after-context
	hits   []Hit
}

func (g *blockGrep) visit(n int64, text string) {
	line := hitLine(n, text)
	kept := g.open[:0]
	for _, h := range g.open {
		if h.After = append(h.After, line); len(h.After) < HitContext {
			kept = append(kept, h)
		} else {
			g.hits = append(g.hits, h)
		}
	}
	g.open = kept
	if g.q.Match(logquery.Visible(text)) {
		h := g.hit
		h.Line, h.Before = line, slices.Clone(g.before)
		g.open = append(g.open, h)
	}
	g.before = append(g.before, line)
	g.before = g.before[max(len(g.before)-HitContext, 0):]
}

// end returns the hits, those whose after-context the block cut short too.
func (g *blockGrep) end() []Hit {
	return append(g.hits, g.open...)
}

// hitLine is a stored line as the daemons send it: its stream read from its
// prefix, its text without it, cut to maxHitLineBytes on a rune boundary.
func hitLine(n int64, text string) msg.LogLine {
	stream, text := logquery.SplitStream(text)
	line := msg.LogLine{N: n, Stream: stream, Text: text}
	if len(text) > maxHitLineBytes {
		cut := maxHitLineBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		line.Text, line.Truncated = text[:cut], true
	}
	return line
}

// utcDay is the UTC day t falls on, as a midnight.
func utcDay(t time.Time) time.Time {
	return t.UTC().Truncate(24 * time.Hour)
}
