package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/timex"
)

type fakePlatform struct{}

func (fakePlatform) InstallationID(context.Context) (string, error) { return "inst-1", nil }
func (fakePlatform) CountUsers(context.Context) (int64, error)      { return 7, nil }
func (fakePlatform) ListActiveOrganizationIDs(context.Context) ([]string, error) {
	return []string{"a", "broken", "b"}, nil
}

type fakeOrgs map[string][2]int64

func (f fakeOrgs) UsageCounts(_ context.Context, orgID string) (int64, int64, error) {
	c, ok := f[orgID]
	if !ok {
		return 0, 0, errors.New("unreachable")
	}
	return c[0], c[1], nil
}

func TestCheckSendsOnlyAggregates(t *testing.T) {
	var got map[string]any
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ua = req.Header.Get("User-Agent")
		body, _ := io.ReadAll(req.Body)
		if err := json.Unmarshal(body, &got); err != nil {
			t.Errorf("decode payload: %v", err)
		}
		_, _ = w.Write([]byte(`{"version":"v1.3.0","ttl":21600}`))
	}))
	defer srv.Close()

	c := &Checker{Version: "v1.2.3", URL: srv.URL}
	src := Source{
		Platform: fakePlatform{},
		Orgs:     fakeOrgs{"a": {3, 10}, "b": {2, 5}},
		Machines: func() int { return 4 },
	}
	a, err := c.check(context.Background(), srv.Client(), src, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if a != (answer{Version: "v1.3.0", TTL: 21600}) {
		t.Errorf("answer = %+v", a)
	}

	// The key set is the privacy contract: a new field must be a deliberate
	// change here and in docs/monitoring.md, never an accident.
	keys := make([]string, 0, len(got))
	for k := range got {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	want := []string{"arch", "id", "machines", "orgs", "os", "runners", "tasks", "users", "version"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("payload keys = %v, want %v", keys, want)
	}
	// The broken org is skipped rather than failing the ping.
	for k, v := range map[string]float64{"orgs": 3, "users": 7, "runners": 5, "tasks": 15, "machines": 4} {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	if got["id"] != "inst-1" || got["version"] != "v1.2.3" {
		t.Errorf("identity fields = %v", got)
	}
	if ua != "runwisp-station/v1.2.3" {
		t.Errorf("User-Agent = %q", ua)
	}
}

func TestCheckErrorsOnNon200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	c := &Checker{URL: srv.URL}
	src := Source{Platform: fakePlatform{}, Orgs: fakeOrgs{}}
	if _, err := c.check(context.Background(), srv.Client(), src, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("check succeeded on HTTP 404")
	}
}

func TestIsNewer(t *testing.T) {
	for _, tc := range []struct {
		latest, current string
		want            bool
	}{
		{"v1.3.0", "v1.2.3", true},
		{"1.3.0", "v1.2.3", true},
		{"v1.2.3", "v1.2.3", false},
		{"v1.2.0", "v1.2.3", false},
		{"v1.2.3", "v1.2.3-rc.1", true},
		{"v1.2.3", "v1.3.0-rc.1", false},
		{"v1.2.3", "dev", false},
		{"", "v1.2.3", false},
	} {
		if got := IsNewer(tc.latest, tc.current); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestNilCheckerHasNoLatest(t *testing.T) {
	var c *Checker
	if got := c.Latest(); got != "" {
		t.Fatalf("nil Latest() = %q", got)
	}
}

// waitClock records every wait Run asks for, so the test can step the fake
// clock exactly when Run is parked on it.
type waitClock struct {
	*timex.FakeClock
	waits chan time.Duration
}

func (c waitClock) After(d time.Duration) <-chan time.Time {
	ch := c.FakeClock.After(d)
	c.waits <- d
	return ch
}

// TestRunFollowsTheAnswers: the first check FirstDelay after boot, the next
// one ttl later (clamped to MinInterval), FallbackInterval after a failure
// (keeping the last answer), and a release that isn't newer clears Latest.
func TestRunFollowsTheAnswers(t *testing.T) {
	answers := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := <-answers
		if body == "" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	clock := waitClock{FakeClock: timex.NewFake(), waits: make(chan time.Duration, 4)}
	c := &Checker{Version: "v1.2.3", URL: srv.URL, Clock: clock, Logger: slog.New(slog.DiscardHandler)}
	src := Source{Platform: fakePlatform{}, Orgs: fakeOrgs{"a": {1, 1}, "b": {1, 1}, "broken": {0, 0}}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = c.Run(ctx, src); close(done) }()
	defer func() { cancel(); <-done }()

	next := func() time.Duration {
		select {
		case d := <-clock.waits:
			return d
		case <-time.After(5 * time.Second):
			t.Fatal("TIMEOUT waiting for Run to wait")
			return 0
		}
	}
	steps := []struct {
		answer     string
		wantLatest string
		wantWait   time.Duration
	}{
		{`{"version":"v1.3.0","ttl":7200}`, "v1.3.0", 2 * time.Hour},
		{"", "v1.3.0", FallbackInterval},
		{`{"version":"v1.4.0","ttl":60}`, "v1.4.0", MinInterval},
		{`{"version":"v1.2.3"}`, "", FallbackInterval},
	}
	wait := next()
	if wait != FirstDelay {
		t.Fatalf("first wait = %v, want %v", wait, FirstDelay)
	}
	for i, st := range steps {
		answers <- st.answer
		clock.Advance(wait)
		wait = next()
		if wait != st.wantWait {
			t.Errorf("step %d: wait = %v, want %v", i, wait, st.wantWait)
		}
		if got := c.Latest(); got != st.wantLatest {
			t.Errorf("step %d: Latest() = %q, want %q", i, got, st.wantLatest)
		}
	}
}
