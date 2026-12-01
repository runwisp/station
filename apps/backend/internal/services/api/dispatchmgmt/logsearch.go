package dispatchmgmt

// logsearch.go greps a terminal execution's log where the station stores it.
// Once the daemon uploads an archive it deletes its local copy, so the
// daemon's log:search only covers running executions and logs kept on
// the runner (LogStorageRunner); everything stored here is searched here.

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/runwisp/station-backend/internal/logobject"
)

// Bounds on one stored-log search. The upload cap limits the compressed size
// only, and logs compress well, so the decompressed scan is capped on its own:
// past maxSearchScanBytes the rest of the log is treated as unsearchable and
// the result reports exhausted. Vars so tests can shrink them.
var (
	maxSearchScanBytes int64 = 512 << 20 // 512 MiB decompressed per search
	maxSearchHitBytes        = 4096      // a hit's text is cut to this many bytes
)

// maxOrgSearches is how many stored logs one org's searches decompress at
// once; more wait. A task-wide search scans up to 25 runs of up to
// maxSearchScanBytes each, and gzip makes that cheap to upload, so without
// it one org's concurrent searches would take every core.
const maxOrgSearches = 2

// SearchSlot waits for one of orgID's scan slots; release gives it back.
// The org-wide search's index source takes them too (logsearch.Deps.Slot).
func (s *Service) SearchSlot(ctx context.Context, orgID string) (release func(), err error) {
	s.searchMu.Lock()
	if s.searches == nil {
		s.searches = map[string]chan struct{}{}
	}
	slots := s.searches[orgID]
	if slots == nil {
		slots = make(chan struct{}, maxOrgSearches)
		s.searches[orgID] = slots
	}
	s.searchMu.Unlock()
	select {
	case slots <- struct{}{}:
		return func() { <-slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// searchCtxEvery is how many lines pass between cancellation checks.
const searchCtxEvery = 4096

// ErrInvalidSearch is a query the matcher refuses (an empty query or a bad
// regex).
var ErrInvalidSearch = errors.New("invalid log search")

// StoredLogSearch is one search over a stored log. Lines carry their absolute
// number, counted from the line the archive starts at; the scan covers lines
// n >= FromLine and stops after Limit hits.
type StoredLogSearch struct {
	Query         string
	Regex         bool
	CaseSensitive bool
	Limit         int64
	FromLine      int64
}

// StoredLogHit is a matching line. Text is the stored line as is (stderr
// lines already carry their stream prefix).
type StoredLogHit struct {
	N    int64
	Text string
}

// StoredLogResult mirrors the daemon's search reply: NextLine resumes a scan
// that stopped at Limit (Exhausted false).
type StoredLogResult struct {
	Hits      []StoredLogHit
	NextLine  int64
	Exhausted bool
}

// SearchStoredLog greps the execution's stored log parts in order.
// ErrLogNotAvailable when the station stores nothing for it (still running,
// or the log stays on the runner); the caller then asks the daemon.
func (s *Service) SearchStoredLog(ctx context.Context, in LogDownloadInput, q StoredLogSearch) (StoredLogResult, error) {
	match, err := newLineMatcher(q.Query, q.Regex, q.CaseSensitive)
	if err != nil {
		return StoredLogResult{}, err
	}
	// terminalLogPath checks the run is the runner's before anything else, so
	// the daemon fallback never runs for a run of another runner.
	key, firstLine, err := s.terminalLogPath(ctx, in)
	if err != nil {
		return StoredLogResult{}, err
	}
	if s.urlIssuer == nil {
		return StoredLogResult{}, ErrLogNotAvailable
	}
	release, err := s.SearchSlot(ctx, in.OrgID)
	if err != nil {
		return StoredLogResult{}, err
	}
	defer release()
	keys := []string{key}
	if logobject.IsChunkPrefix(key) {
		if keys, err = s.urlIssuer.ListKeys(ctx, key); err != nil {
			return StoredLogResult{}, fmt.Errorf("dispatchmgmt: list chunks: %w", err)
		}
		if len(keys) == 0 {
			return StoredLogResult{}, ErrLogNotAvailable
		}
	}

	res := StoredLogResult{Hits: []StoredLogHit{}, Exhausted: true}
	sc := scanState{n: firstLine, budget: maxSearchScanBytes}
	for _, k := range keys {
		stop, err := s.scanStoredPart(ctx, k, &sc, q, match, &res)
		if err != nil {
			return StoredLogResult{}, err
		}
		if stop {
			break
		}
	}
	return res, nil
}

// scanState carries the line count and the remaining decompressed-byte budget
// across a search's parts.
type scanState struct {
	n      int64
	budget int64
}

// scanStoredPart scans one gzip part, continuing the scan state across parts.
// It reports stop once the hit budget is spent with lines left, or once the
// byte budget is spent.
func (s *Service) scanStoredPart(ctx context.Context, key string, st *scanState, q StoredLogSearch, match func(string) bool, res *StoredLogResult) (bool, error) {
	f, err := s.urlIssuer.OpenKey(ctx, key)
	if errors.Is(err, fs.ErrNotExist) {
		return false, ErrLogNotAvailable
	}
	if err != nil {
		return false, fmt.Errorf("dispatchmgmt: open log %s: %w", key, err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return false, fmt.Errorf("dispatchmgmt: read log %s: %w", key, err)
	}
	defer zr.Close()

	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for sc.Scan() {
		line := st.n
		st.n++
		if st.budget -= int64(len(sc.Bytes())) + 1; st.budget < 0 {
			return true, nil
		}
		if line%searchCtxEvery == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		if line < q.FromLine || !match(sc.Text()) {
			continue
		}
		if q.Limit > 0 && int64(len(res.Hits)) >= q.Limit {
			res.NextLine = line
			res.Exhausted = false
			return true, nil
		}
		res.Hits = append(res.Hits, StoredLogHit{N: line, Text: truncateHit(sc.Text())})
	}
	if err := sc.Err(); err != nil {
		return false, fmt.Errorf("dispatchmgmt: scan log %s: %w", key, err)
	}
	return false, nil
}

// truncateHit cuts a hit's text to maxSearchHitBytes without splitting a
// UTF-8 sequence.
func truncateHit(text string) string {
	if len(text) <= maxSearchHitBytes {
		return text
	}
	cut := maxSearchHitBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// newLineMatcher matches like the daemon's search: a substring, or an RE2
// pattern when regex is set; case-insensitive unless caseSensitive.
func newLineMatcher(q string, regex, caseSensitive bool) (func(string) bool, error) {
	if q == "" {
		return nil, fmt.Errorf("%w: empty query", ErrInvalidSearch)
	}
	if regex {
		pat := q
		if !caseSensitive {
			pat = "(?i)" + pat
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidSearch, err)
		}
		return re.MatchString, nil
	}
	if caseSensitive {
		return func(s string) bool { return strings.Contains(s, q) }, nil
	}
	lq := strings.ToLower(q)
	return func(s string) bool { return strings.Contains(strings.ToLower(s), lq) }, nil
}
