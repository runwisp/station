package dispatchmgmt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
)

func TestReadStoredLog(t *testing.T) {
	ctx := context.Background()
	in := RunRef{OrgID: "o1", RunnerID: "r1", ExecutionID: "e1"}
	key := logobject.LogObjectKey("o1", "e1", time.Unix(0, 0))
	exec := domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusOK, LogPath: &key, LogFirstLine: 10}
	svc := storedLogService(exec, memStore{key: gz(t, "a\n[ERR] b\n[SYSTEM] c\nd\n")}) // lines 10 to 13

	for name, tc := range map[string]struct {
		from, limit int64
		first       int64
		texts       string
		final       bool
	}{
		"whole log":            {0, 100, 10, "abcd", true},
		"page":                 {11, 2, 11, "bc", false},
		"page up to the end":   {12, 2, 12, "cd", true},
		"tail":                 {-2, 100, 12, "cd", true},
		"tail past the start":  {-100, 100, 10, "abcd", true},
		"tail longer than cap": {-3, 1, 11, "b", false},
		"past the end":         {14, 100, 0, "", true},
	} {
		lines, final, err := svc.ReadStoredLog(ctx, in, tc.from, tc.limit, true)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		texts := ""
		for i, l := range lines {
			texts += l.Text
			if l.N != tc.first+int64(i) {
				t.Errorf("%s: line %d numbered %d, want %d", name, i, l.N, tc.first+int64(i))
			}
		}
		if texts != tc.texts || final != tc.final {
			t.Errorf("%s = %q final=%v, want %q final=%v", name, texts, final, tc.texts, tc.final)
		}
	}

	lines, _, _ := svc.ReadStoredLog(ctx, in, 0, 100, true)
	if lines[0].Stream != "stdout" || lines[1].Stream != "stderr" || lines[2].Stream != "system" {
		t.Errorf("streams = %+v", lines)
	}

	defer func(n int) { maxRangeBytes = n }(maxRangeBytes)
	maxRangeBytes = 1
	if lines, final, err := svc.ReadStoredLog(ctx, in, 11, 100, true); err != nil || len(lines) != 1 || final {
		t.Errorf("byte-capped page = %+v final=%v, %v; want one line, not final", lines, final, err)
	}
}

// Chunks may still lack the end of the log, so archiveOnly leaves them out.
func TestReadStoredLog_Chunks(t *testing.T) {
	ctx := context.Background()
	in := RunRef{OrgID: "o1", RunnerID: "r1", ExecutionID: "e1"}
	prefix := logobject.ChunkPrefix("o1", "e1")
	exec := domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusCrashed, LogPath: &prefix}
	svc := storedLogService(exec, memStore{
		logobject.ChunkKey("o1", "e1", 0): gz(t, "a\nb\n"),
		logobject.ChunkKey("o1", "e1", 1): gz(t, "c\n"),
	})
	if _, _, err := svc.ReadStoredLog(ctx, in, 0, 100, true); !errors.Is(err, ErrLogNotAvailable) {
		t.Errorf("archiveOnly err = %v, want ErrLogNotAvailable", err)
	}
	lines, final, err := svc.ReadStoredLog(ctx, in, -2, 100, false)
	if err != nil || !final || len(lines) != 2 || lines[0].N != 1 || lines[1].Text != "c" {
		t.Errorf("chunks = %+v final=%v, %v", lines, final, err)
	}
}
