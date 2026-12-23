package dispatchmgmt

import (
	"context"

	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/msg"
)

// maxRangeBytes ends a page of stored lines early, so a log of very long lines
// can't build a huge response. A page always has at least one line. Var so
// tests can shrink it.
var maxRangeBytes = 8 << 20

// ReadStoredLog returns up to limit lines of the execution's stored log from
// absolute line fromLine on; a negative fromLine starts that many lines before
// the end. final reports that the page reaches the end of the log. Like a
// search, it reads the first maxSearchScanBytes only.
//
// ErrLogNotAvailable when the station stores nothing for it, or, with
// archiveOnly, only a streamed run's chunks (see storedLogKeys).
func (s *Service) ReadStoredLog(ctx context.Context, in RunRef, fromLine, limit int64, archiveOnly bool) (lines []msg.LogLine, final bool, err error) {
	keys, firstLine, err := s.storedLogKeys(ctx, in, archiveOnly)
	if err != nil {
		return nil, false, err
	}
	release, err := s.SearchSlot(ctx, in.OrgID)
	if err != nil {
		return nil, false, err
	}
	defer release()

	if fromLine < 0 {
		// Counted in a pass of its own, so a tail needs no buffer of its size.
		end := firstLine
		if err := s.scanStored(ctx, keys, firstLine, func(n int64, _ []byte) bool {
			end = n + 1
			return false
		}); err != nil {
			return nil, false, err
		}
		fromLine = max(end+fromLine, firstLine)
	}

	final = true
	size := 0
	err = s.scanStored(ctx, keys, firstLine, func(n int64, text []byte) bool {
		if n < fromLine {
			return false
		}
		if int64(len(lines)) >= limit || len(lines) > 0 && size+len(text) > maxRangeBytes {
			final = false
			return true
		}
		size += len(text)
		stream, line := logquery.SplitStream(string(text))
		lines = append(lines, msg.LogLine{N: n, Stream: stream, Text: line})
		return false
	})
	if err != nil {
		return nil, false, err
	}
	return lines, final, nil
}
