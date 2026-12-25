package dispatchmgmt

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
)

type storedLogRepo struct {
	fakeRepo
	exec domain.Execution
}

func (r *storedLogRepo) GetExecutionByID(context.Context, string) (domain.Execution, error) {
	return r.exec, nil
}

// memStore holds gzip objects by key.
type memStore map[string][]byte

func (m memStore) PresignGetByKey(context.Context, string, time.Duration) (string, error) {
	return "", nil
}
func (m memStore) PresignPutByKey(context.Context, string, time.Duration) (string, error) {
	return "", nil
}
func (m memStore) ListKeys(_ context.Context, prefix string) ([]string, error) {
	var keys []string
	for k := range m {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys, nil
}
func (m memStore) OpenKey(_ context.Context, key string) (io.ReadCloser, error) {
	b, ok := m[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func gz(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type storedLogRepoFor struct{ repo *storedLogRepo }

func (f storedLogRepoFor) Open(context.Context, string) (Repo, func(), error) {
	return f.repo, func() {}, nil
}

func storedLogService(exec domain.Execution, store memStore) *Service {
	repo := &storedLogRepo{fakeRepo: fakeRepo{runner: domain.Runner{ID: "r1"}}, exec: exec}
	return New(Deps{Repo: storedLogRepoFor{repo: repo}, URLIssuer: store})
}

func TestSearchStoredLog(t *testing.T) {
	ctx := context.Background()
	in := RunRef{OrgID: "o1", RunnerID: "r1", ExecutionID: "e1"}
	prefix := logobject.ChunkPrefix("o1", "e1")
	// A streamed run's two chunks; line numbers continue across parts.
	store := memStore{
		logobject.ChunkKey("o1", "e1", 0): gz(t, "start\nTick 1\n"),
		logobject.ChunkKey("o1", "e1", 1): gz(t, "[ERR] \x1b[31mti\x1b[1mck 2\x1b[0m\ndone\ntick 3\n"),
	}
	exec := domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusOK, LogPath: &prefix}
	svc := storedLogService(exec, store)

	res, err := svc.SearchStoredLog(ctx, in, StoredLogSearch{Query: "tick"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Exhausted || len(res.Hits) != 3 || res.Hits[0].N != 1 || res.Hits[1].N != 2 || res.Hits[1].Stream != "stderr" || !strings.HasPrefix(res.Hits[1].Text, "\x1b[31mti") || res.Hits[2].N != 4 {
		t.Fatalf("case-insensitive search = %+v", res)
	}

	res, err = svc.SearchStoredLog(ctx, in, StoredLogSearch{Query: "tick", Limit: 1, FromLine: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Exhausted || len(res.Hits) != 1 || res.Hits[0].N != 2 || res.NextLine != 4 {
		t.Fatalf("paged search = %+v", res)
	}

	res, err = svc.SearchStoredLog(ctx, in, StoredLogSearch{Query: `^tick \d$`, Regex: true, CaseSensitive: true})
	// Matches what the viewer shows: no stream prefix, no color codes.
	if err != nil || len(res.Hits) != 2 || res.Hits[0].N != 2 || res.Hits[1].N != 4 {
		t.Fatalf("regex search = %+v, %v", res, err)
	}

	if _, err := svc.SearchStoredLog(ctx, in, StoredLogSearch{Query: "(", Regex: true}); !errors.Is(err, ErrInvalidSearch) {
		t.Fatalf("bad regex err = %v, want ErrInvalidSearch", err)
	}

	// An archive the runner rotated numbers its lines from where it starts.
	archive := logobject.LogObjectKey("o1", "e1", time.Unix(0, 0))
	rotated := domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusOK, LogPath: &archive, LogFirstLine: 500}
	res, err = storedLogService(rotated, memStore{archive: gz(t, "a\ntick\n")}).SearchStoredLog(ctx, in, StoredLogSearch{Query: "tick"})
	if err != nil || len(res.Hits) != 1 || res.Hits[0].N != 501 {
		t.Fatalf("rotated archive search = %+v, %v", res, err)
	}

	running := exec
	running.Status = domain.ExecutionStatusRunning
	if _, err := storedLogService(running, store).SearchStoredLog(ctx, in, StoredLogSearch{Query: "tick"}); !errors.Is(err, ErrLogNotAvailable) {
		t.Fatalf("running execution err = %v, want ErrLogNotAvailable", err)
	}
}

// The scan stops at the decompressed-byte budget, honours cancellation, and
// cuts long hits without splitting a rune.
func TestSearchStoredLogBounds(t *testing.T) {
	ctx := context.Background()
	in := RunRef{OrgID: "o1", RunnerID: "r1", ExecutionID: "e1"}
	key := logobject.LogObjectKey("o1", "e1", time.Now())
	store := memStore{key: gz(t, "hit 1\nhit 2\nhit 3\n"+strings.Repeat("é", 10)+" hit\n")}
	svc := storedLogService(domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusOK, LogPath: &key}, store)

	defer func(b int64, h int) { maxSearchScanBytes, maxSearchHitBytes = b, h }(maxSearchScanBytes, maxSearchHitBytes)
	maxSearchScanBytes, maxSearchHitBytes = 12, 5 // two 6-byte lines

	res, err := svc.SearchStoredLog(ctx, in, StoredLogSearch{Query: "hit"})
	if err != nil || !res.Exhausted || len(res.Hits) != 2 {
		t.Fatalf("capped search = %+v, %v; want the first two hits, exhausted", res, err)
	}

	maxSearchScanBytes = 1 << 20
	res, err = svc.SearchStoredLog(ctx, in, StoredLogSearch{Query: "hit", FromLine: 3})
	if err != nil || len(res.Hits) != 1 || res.Hits[0].Text != "éé" {
		t.Fatalf("long hit = %+v, %v; want it cut to whole runes", res, err)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := svc.SearchStoredLog(cancelled, in, StoredLogSearch{Query: "hit"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled search err = %v, want context.Canceled", err)
	}
}

// An org decompresses at most maxOrgSearches stored logs at once; the next
// search waits for a slot, another org's doesn't.
func TestSearchSlotsPerOrg(t *testing.T) {
	s := &Service{}
	ctx := context.Background()
	for range maxOrgSearches {
		if _, err := s.SearchSlot(ctx, "org-1"); err != nil {
			t.Fatal(err)
		}
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := s.SearchSlot(short, "org-1"); err == nil {
		t.Fatal("a search past the org's slots didn't wait")
	}
	release, err := s.SearchSlot(ctx, "org-2")
	if err != nil {
		t.Fatal(err)
	}
	release()
}
