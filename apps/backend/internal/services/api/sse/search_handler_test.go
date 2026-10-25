package sse

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/logsearch"
)

// searchRequest serves one org-wide search as a caller holding perms; the
// source records the request it got and emits a source state and a hit.
func searchRequest(t *testing.T, perms []string, query string) (*httptest.ResponseRecorder, *logsearch.Request) {
	t.Helper()
	var got *logsearch.Request
	src := func(_ context.Context, req logsearch.Request, m *logsearch.Merger) bool {
		got = &req
		m.Source(logsearch.SourceEvent{Source: logsearch.SourceRunner, RunnerID: "r1", Name: "r1", State: logsearch.StateDone})
		m.Hits(logsearch.SourceRunner, "r1", []logsearch.Hit{{RunID: "e1", TaskID: "t1", TaskName: "backup", RunnerID: "r1",
			Line: msg.LogLine{N: 4, Stream: "stdout", Text: "boom"}}})
		return false
	}
	h := NewSearchHandler(slog.New(slog.DiscardHandler), src)
	h.clock = timex.NewFake()
	sess := session("org-1", perms)
	mux := chi.NewRouter()
	mux.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(middleware.WithSession(r.Context(), sess)))
		})
	})
	mux.Get("/api/v1/orgs/{orgId}/logs/search", h.ServeHTTP)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/orgs/org-1/logs/search?"+query, nil))
	return rr, got
}

func TestSearchHandler_Streams(t *testing.T) {
	rr, got := searchRequest(t, []string{"logs.read"}, "q=boom&case=true&task=t1&runner=r1&from=1&to=2")
	if rr.Code != http.StatusOK || got == nil {
		t.Fatalf("status = %d, body %s", rr.Code, rr.Body)
	}
	if !slices.Equal(got.Tasks, []string{"t1"}) || !slices.Equal(got.Runners, []string{"r1"}) || got.Since != 1 || got.Until != 2 ||
		!got.CaseSensitive || got.OrgID != "org-1" || len(got.Query.Terms()) != 1 {
		t.Fatalf("request = %+v", got)
	}
	want := `event: source
data: {"source":"runner","runnerId":"r1","name":"r1","state":"done","progress":{"runsScanned":0,"runsTotal":0,"bytesScanned":0}}

event: hits
data: {"source":"runner","runnerId":"r1","hits":[{"runId":"e1","taskId":"t1","taskName":"backup","runnerId":"r1","line":{"n":4,"stream":"stdout","text":"boom"},"before":[],"after":[]}]}

event: done
data: {"truncated":false,"elapsedMs":0}

`
	if body := rr.Body.String(); body != want {
		t.Fatalf("body =\n%s\nwant\n%s", body, want)
	}
}

func TestSearchHandler_Refusals(t *testing.T) {
	for _, c := range []struct {
		name  string
		perms []string
		query string
		code  int
	}{
		{"query without a 3-letter word", []string{"logs.read"}, "q=ab", http.StatusUnprocessableEntity},
		{"bad from", []string{"logs.read"}, "q=boom&from=yesterday", http.StatusBadRequest},
		{"no log permission", []string{"tasks.read"}, "q=boom", http.StatusForbidden},
		{"a task the caller may not read", []string{"logs.[t1].read"}, "q=boom&task=t2", http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			rr, got := searchRequest(t, c.perms, c.query)
			if rr.Code != c.code || got != nil {
				t.Fatalf("status = %d (searched: %v), want %d", rr.Code, got != nil, c.code)
			}
			if !strings.Contains(rr.Body.String(), `"error"`) {
				t.Fatalf("body = %s", rr.Body)
			}
		})
	}
}

// A caller who may read only some tasks' logs searches those.
func TestSearchHandler_ScopedCaller(t *testing.T) {
	rr, got := searchRequest(t, []string{"logs.[t1].read", "logs.[t2].*"}, "q=boom")
	if rr.Code != http.StatusOK || got == nil || !slices.Equal(got.Tasks, []string{"t1", "t2"}) {
		t.Fatalf("status = %d, request %+v", rr.Code, got)
	}
}
