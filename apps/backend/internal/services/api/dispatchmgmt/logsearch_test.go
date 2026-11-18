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
	in := LogDownloadInput{OrgID: "o1", RunnerID: "r1", ExecutionID: "e1"}
	prefix := logobject.ChunkPrefix("o1", "e1")
	// A streamed run's two chunks; line numbers continue across parts.
	store := memStore{
		logobject.ChunkKey("o1", "e1", 0): gz(t, "start\nTick 1\n"),
		logobject.ChunkKey("o1", "e1", 1): gz(t, "[ERR] tick 2\ndone\ntick 3\n"),
	}
	exec := domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusOK, LogPath: &prefix}
	svc := storedLogService(exec, store)

	res, err := svc.SearchStoredLog(ctx, in, StoredLogSearch{Query: "tick"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Exhausted || len(res.Hits) != 3 || res.Hits[0].N != 1 || res.Hits[1].N != 2 || res.Hits[1].Text != "[ERR] tick 2" || res.Hits[2].N != 4 {
		t.Fatalf("case-insensitive search = %+v", res)
	}

