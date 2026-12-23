package runshandlers_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
)

// ---------- log range tests ----------

// seedLogRun seeds the run the log range tests read: exe-1 on runner r.
func (h *harness) seedLogRun() {
	h.seedRunner("org-1", "r")
	h.seedExecution("org-1", domain.Execution{ID: "exe-1", RunnerID: "r"})
}

// The range read goes to the runner, so a run of another runner (or none)
// must be refused before any replay request.
func TestLogRangeRunOfAnotherRunnerReturns404(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "logs.read")
	h.seedRunner("org-1", "r1")
	h.seedRunner("org-1", "r2")
	h.seedExecution("org-1", domain.Execution{ID: "exe-1", RunnerID: "r2"})
	for _, path := range []string{"r1/runs/exe-1/logs", "r1/runs/missing/logs"} {
		res := do(t, c, http.MethodGet, h.srv.URL+"/api/v1/orgs/org-1/runners/"+path, "", nil)
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", path, res.StatusCode)
		}
	}
	if len(h.replay.inputs) != 0 {
		t.Errorf("expected no replay, got %d", len(h.replay.inputs))
	}
}

func TestLogRangeUnauthenticatedReturns401(t *testing.T) {
	h := newHarness(t)
	res, err := http.Get(h.srv.URL + "/api/v1/orgs/org-1/runners/r/runs/exe-1/logs")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", res.StatusCode)
	}
}

func TestLogRangeMissingPermissionReturns403(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "tasks.read") // logs.read required
	res := do(t, c, http.MethodGet,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
	if len(h.replay.inputs) != 0 {
		t.Errorf("expected no replay on 403, got %d", len(h.replay.inputs))
	}
}

func TestLogRangeHappyPath_ReturnsLines(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "logs.read")
	h.seedLogRun()
	h.replay.page = logreplay.Page{
		Lines: []msg.LogLine{
			{N: 40, Ts: 1700000000000, Stream: "stdout", Text: "hello"},
			{N: 41, Stream: "stderr", Text: "boom", Continued: true},
		},
		Final: true,
	}

	res := do(t, c, http.MethodGet,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs?fromLine=40&limit=2", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}

	if len(h.replay.inputs) != 1 {
		t.Fatalf("replays=%d, want 1", len(h.replay.inputs))
	}
	in := h.replay.inputs[0]
	if in.OrgID != "org-1" || in.RunnerID != "r" || in.ExecutionID != "exe-1" {
		t.Errorf("replay identity: %+v", in)
	}
	if in.FromLine != 40 || in.Limit != 2 {
		t.Errorf("replay window: fromLine=%d limit=%d", in.FromLine, in.Limit)
	}

	var body struct {
		Lines []struct {
			N         int64  `json:"n"`
			Ts        int64  `json:"ts"`
			Stream    string `json:"stream"`
			Text      string `json:"text"`
			Continued bool   `json:"continued"`
		} `json:"lines"`
		Final bool `json:"final"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.Final {
		t.Error("final lost")
	}
	if len(body.Lines) != 2 {
		t.Fatalf("lines=%d, want 2", len(body.Lines))
	}
	if body.Lines[0].N != 40 || body.Lines[0].Ts != 1700000000000 || body.Lines[0].Stream != "stdout" || body.Lines[0].Text != "hello" {
		t.Errorf("line 0: %+v", body.Lines[0])
	}
	if body.Lines[1].N != 41 || body.Lines[1].Stream != "stderr" || !body.Lines[1].Continued {
		t.Errorf("line 1: %+v", body.Lines[1])
	}
}

func TestLogRangeNegativeFromLineTail(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "logs.read")
	h.seedLogRun()
	res := do(t, c, http.MethodGet,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs?fromLine=-1000", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if len(h.replay.inputs) != 1 {
		t.Fatalf("replays=%d, want 1", len(h.replay.inputs))
	}
	if h.replay.inputs[0].FromLine != -1000 {
		t.Errorf("fromLine=%d, want -1000", h.replay.inputs[0].FromLine)
	}
	// Absent limit defaults to the cap.
	if h.replay.inputs[0].Limit != 5000 {
		t.Errorf("limit=%d, want 5000", h.replay.inputs[0].Limit)
	}
}

func TestLogRangeEmptyPage_LinesIsArray(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "logs.read")
	h.seedLogRun()
	res := do(t, c, http.MethodGet,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["lines"]) != "[]" {
		t.Errorf("lines = %s, want []", raw["lines"])
	}
}

func TestLogRangeNoReplyReturns504(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "logs.read")
	h.seedLogRun()
	h.replay.err = logreplay.ErrNoReply
	res := do(t, c, http.MethodGet,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs", "", nil)
	defer res.Body.Close()
	if res.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504", res.StatusCode)
	}
}

func TestLogRangeOversizedLimitClamped(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "logs.read")
	h.seedLogRun()
	res := do(t, c, http.MethodGet,
		h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs?limit=999999", "", nil)
	defer res.Body.Close()
	// huma rejects limit > maximum via schema validation.
	if res.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", res.StatusCode)
	}
	if len(h.replay.inputs) != 0 {
		t.Errorf("expected no replay on validation error, got %d", len(h.replay.inputs))
	}
}

// memBlobs is the station's log storage: gzipped text by key.
type memBlobs map[string]string

func (memBlobs) PresignGetByKey(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

func (memBlobs) PresignPutByKey(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

func (m memBlobs) ListKeys(_ context.Context, prefix string) ([]string, error) {
	var keys []string
	for k := range m {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func (m memBlobs) OpenKey(_ context.Context, key string) (io.ReadCloser, error) {
	text, ok := m[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(text))
	_ = zw.Close()
	return io.NopCloser(&buf), nil
}

// A finished run's log comes from the station's archive: the runner deletes its
// copy after the upload and answers with no lines. A streamed run's chunks may
// still lack the end, so the runner goes first there.
func TestLogRangeStoredLog(t *testing.T) {
	archive := logobject.LogObjectKey("org-1", "exe-1", time.Unix(0, 0))
	chunks := logobject.ChunkPrefix("org-1", "exe-1")
	onRunner := logreplay.Page{Lines: []msg.LogLine{{Text: "from runner"}}, Final: true}
	for name, tc := range map[string]struct {
		logPath string
		page    logreplay.Page
		err     error
		want    string
		replays int
	}{
		"archive":                      {archive, logreplay.Page{Final: true}, nil, "stored", 0},
		"chunks, runner has the log":   {chunks, onRunner, nil, "from runner", 1},
		"chunks, runner has nothing":   {chunks, logreplay.Page{Final: true}, nil, "stored", 1},
		"chunks, runner doesn't reply": {chunks, logreplay.Page{}, logreplay.ErrNoReply, "stored", 1},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			c := h.authedClient(t, "org-1", "logs.read")
			h.seedRunner("org-1", "r")
			h.seedExecution("org-1", domain.Execution{ID: "exe-1", RunnerID: "r", Status: domain.ExecutionStatusOK, LogPath: &tc.logPath})
			h.blobs[archive] = "stored\n"
			h.blobs[logobject.ChunkKey("org-1", "exe-1", 0)] = "stored\n"
			h.replay.page, h.replay.err = tc.page, tc.err

			var body struct {
				Lines []struct {
					Text string `json:"text"`
				} `json:"lines"`
				Final bool `json:"final"`
			}
			if code := getJSON(t, c, h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs?fromLine=-100", &body); code != http.StatusOK {
				t.Fatalf("status = %d, want 200", code)
			}
			if len(body.Lines) != 1 || body.Lines[0].Text != tc.want || !body.Final {
				t.Errorf("body = %+v, want the line %q, final", body, tc.want)
			}
			if len(h.replay.inputs) != tc.replays {
				t.Errorf("replays = %d, want %d", len(h.replay.inputs), tc.replays)
			}
		})
	}
}

// The runner deletes its copy a moment before the archive is recorded; a read
// in between waits for the archive instead of returning an empty log.
func TestLogRangeArchiveRecordedLate(t *testing.T) {
	h := newHarness(t)
	c := h.authedClient(t, "org-1", "logs.read")
	h.seedRunner("org-1", "r")
	run := domain.Execution{ID: "exe-1", RunnerID: "r", Status: domain.ExecutionStatusOK}
	h.seedExecution("org-1", run)
	archive := logobject.LogObjectKey("org-1", "exe-1", time.Unix(0, 0))
	h.blobs[archive] = "stored\n"
	h.replay.page = logreplay.Page{Final: true}
	run.LogPath = &archive
	time.AfterFunc(50*time.Millisecond, func() { h.seedExecution("org-1", run) })

	var body struct {
		Lines []struct {
			Text string `json:"text"`
		} `json:"lines"`
	}
	if code := getJSON(t, c, h.srv.URL+"/api/v1/orgs/org-1/runners/r/runs/exe-1/logs", &body); code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if len(body.Lines) != 1 || body.Lines[0].Text != "stored" {
		t.Errorf("lines = %+v, want the archived one", body.Lines)
	}
}
