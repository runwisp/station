package licensing

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/licenseserver"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// memStore is an in-memory Store; it outlives a Service to model a restart.
type memStore struct {
	samples map[time.Time]int
	lease   core.LicenseLease
	users   int64
}

func newMemStore() *memStore {
	return &memStore{samples: map[time.Time]int{}}
}

func (m *memStore) RecordLicenseSample(_ context.Context, hour time.Time, machines int, cutoff time.Time) error {
	m.samples[hour] = max(m.samples[hour], machines)
	for h := range m.samples {
		if h.Before(cutoff) {
			delete(m.samples, h)
		}
	}
	return nil
}

func (m *memStore) LicenseSamplesSince(_ context.Context, since time.Time) ([]int, error) {
	var out []int
	for h, n := range m.samples {
		if !h.Before(since) {
			out = append(out, n)
		}
	}
	return out, nil
}

func (m *memStore) LicenseLease(context.Context) (core.LicenseLease, error) { return m.lease, nil }
func (m *memStore) SetLicenseLease(_ context.Context, l core.LicenseLease) error {
	m.lease = l
	return nil
}
func (m *memStore) InstallationID(context.Context) (string, error) { return "inst-1", nil }
func (m *memStore) CountUsers(context.Context) (int64, error)      { return m.users, nil }

// live is the set of connected machines, by core.LiveMachineKey.
type live map[string]bool

func (l live) LiveMachines() []string {
	out := make([]string, 0, len(l))
	for fp := range l {
		out = append(out, fp)
	}
	return out
}

func fleet(n int) live {
	l := live{}
	for i := range n {
		l[key(fmt.Sprintf("m%d", i))] = true
	}
	return l
}

type rig struct {
	t     *testing.T
	clock *timex.FakeClock
	store *memStore
	live  live
	svc   *Service
	// server is the license server; nil for none.
	server *fakeServer
}

func newRig(t *testing.T, key string, l live) *rig {
	r := &rig{t: t, clock: timex.NewFakeAt(time.Date(2026, 11, 1, 0, 30, 0, 0, time.UTC)), store: newMemStore(), live: l}
	r.boot(key)
	return r
}

// boot starts a fresh Service on the same store, like a station restart.
// leases is the rig's license server, nil (not a nil *fakeServer) without one.
func (r *rig) leases() LeaseServer {
	if r.server == nil {
		return nil
	}
	return r.server
}

func (r *rig) boot(key string) {
	r.svc = New(Deps{Key: key, Store: r.store, Live: r.live, Clock: r.clock, Leases: r.leases(), Version: "v0.2.0", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := r.svc.Load(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

// hours runs Run's hourly tick n times: a sample, then a due renewal.
func (r *rig) hours(n int) {
	for range n {
		r.clock.Advance(time.Hour)
		if err := r.svc.Sample(context.Background()); err != nil {
			r.t.Fatal(err)
		}
		r.svc.renewIfDue(context.Background())
	}
}

// key is the live entry of the daemon with fingerprint fp on runner-fp.
func key(fp string) string { return core.LiveMachineKey("org", "runner-"+fp, fp) }

func TestCommunityNeverLimitsMachines(t *testing.T) {
	r := newRig(t, "", fleet(500))
	r.hours(48)
	st := r.svc.Status()
	if st.Kind != KindCommunity || st.Limit != 0 || st.Machines != 500 || st.Over() || st.Licensed() {
		t.Fatalf("got %+v", st)
	}
}

func TestContainerRestartingHourlyCountsOnce(t *testing.T) {
	r := newRig(t, "", fleet(9))
	for h := range 720 {
		// A container without a volume comes back with a new fingerprint.
		delete(r.live, key(fmt.Sprintf("container-%d", h-1)))
		r.live[key(fmt.Sprintf("container-%d", h))] = true
		r.hours(1)
	}
	if st := r.svc.Status(); st.Machines != 10 {
		t.Fatalf("want 10 machines: %+v", st)
	}
}

