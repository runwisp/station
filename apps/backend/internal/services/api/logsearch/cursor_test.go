package logsearch

import (
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logindex/bloomshard"
)

// A page of stored logs stops at pageRuns runs with hits, without reading
// the rest; the next page picks up after its cursor, and the last page has
// none.
func TestSearchIndex_Pages(t *testing.T) {
	old := pageRuns
	pageRuns = 2
	t.Cleanup(func() { pageRuns = old })

	blobs := &readCounter{memBlobs: memBlobs{}, reads: map[string]int{}}
	yesterday, today := time.Unix(0, 0).UTC(), time.Unix(0, 0).UTC().AddDate(0, 0, 1)
	at := today.UnixMilli()
	e1 := archived(t, blobs.memBlobs, "e1", "t1", 1000, []string{"boom"}, 0)
	e2 := archived(t, blobs.memBlobs, "e2", "t1", at+2, []string{"boom"}, 0)
	e3 := archived(t, blobs.memBlobs, "e3", "t1", at+3, []string{"boom"}, 0)
	e4 := archived(t, blobs.memBlobs, "e4", "t1", at+4, []string{"boom"}, 0)
	s1, s2 := packed(t, blobs.memBlobs, "s1", e1), packed(t, blobs.memBlobs, "s2", e2, e3, e4)
	s1.Day, s2.Day = yesterday, today
	store := &fakeStore{
		runs:   map[string]domain.RunTask{"e1": runTask("t1"), "e2": runTask("t1"), "e3": runTask("t1"), "e4": runTask("t1")},
		shards: []logindex.Shard{s1, s2},
	}
	page := func(after *IndexCursor) (runs []string, next string) {
		t.Helper()
		s := startSearch(t, store, fakeFleet{}, Request{Query: parse(t, "boom"), After: after}, DefaultMaxHits, Deps{Blobs: blobs, Index: &bloomshard.Index{}})
		s.wait(t)
		for _, h := range s.hits() {
			runs = append(runs, h.RunID)
		}
		return runs, s.merger.Next()
	}

	runs, next := page(nil)
	if !slices.Equal(runs, []string{"e4", "e3"}) || next == "" {
		t.Fatalf("page 1: runs %v, next %q; want e4, e3 and a cursor", runs, next)
	}
	if blobs.reads[e2.Key]+blobs.reads[s1.Key] != 0 {
		t.Fatalf("page 1 read past its runs: %v", blobs.reads)
	}

	c, err := ParseIndexCursor(next)
	if err != nil || c.String() != next {
		t.Fatalf("cursor %q round-trips to %v, %v", next, c, err)
	}
	runs, next = page(&c)
	if !slices.Equal(runs, []string{"e2", "e1"}) || next != "" {
		t.Fatalf("page 2: runs %v, next %q; want e2, e1 and no cursor", runs, next)
	}
}

func TestParseIndexCursor_Refuses(t *testing.T) {
	for _, s := range []string{"x", "1.2", "1.2.", "a.2.r", "1.b.r"} {
		if _, err := ParseIndexCursor(s); err == nil {
			t.Errorf("ParseIndexCursor(%q) took it", s)
		}
	}
}
