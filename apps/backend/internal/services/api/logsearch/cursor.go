package logsearch

// cursor.go pages the stored-log search. A page stops once it has hits from
// pageRuns runs and hands back a cursor; the next page (?after=) goes on
// from there. Stopping early is what saves the blob reads: a broad query
// matches far more runs than anyone scrolls through, and every candidate
// block read is a ranged GET. The runners' logs aren't paged: they cost no
// blob reads and are searched in full on the first page.

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/runwisp/station-backend/internal/logindex"
)

// pageRuns is how many runs with hits one page of stored logs returns. A
// var so tests can lower it.
var pageRuns = 20

// IndexCursor is where a page of the stored-log search stopped: the day it
// was reading (unix seconds of its UTC midnight) and the last run it read
// in that day, in the search's order (newest start first, then run ID).
type IndexCursor struct {
	Day     int64
	Started int64
	RunID   string
}

// String is the cursor as the API hands it out, opaque to clients.
func (c IndexCursor) String() string {
	return fmt.Sprintf("%d.%d.%s", c.Day, c.Started, c.RunID)
}

// ErrBadCursor is ParseIndexCursor's error for a cursor it didn't hand out.
var ErrBadCursor = errors.New("after must be a cursor from an earlier page")

// ParseIndexCursor reads a cursor String made.
func ParseIndexCursor(s string) (IndexCursor, error) {
	parts := strings.SplitN(s, ".", 3)
	if len(parts) != 3 || parts[2] == "" {
		return IndexCursor{}, ErrBadCursor
	}
	day, err1 := strconv.ParseInt(parts[0], 10, 64)
	started, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil {
		return IndexCursor{}, ErrBadCursor
	}
	return IndexCursor{Day: day, Started: started, RunID: parts[2]}, nil
}

// passed reports whether an earlier page already read e: it comes no later
// than the cursor in the search's order.
func (c IndexCursor) passed(e logindex.Entry) bool {
	return e.Started > c.Started || (e.Started == c.Started && e.RunID >= c.RunID)
}
