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

// StoredLogSearch is one search over a stored log. Lines are numbered from 0
// in log order, as the dashboard numbers an archive; the scan covers lines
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

