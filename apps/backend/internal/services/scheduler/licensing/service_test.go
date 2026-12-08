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

func TestPercentileIgnoresTwoHourSpike(t *testing.T) {
	r := newRig(t, "", fleet(5))
	r.hours(300)
	for i := range 45 {
		r.live[key(fmt.Sprintf("spike-%d", i))] = true
	}
	r.hours(2)
	r.live = fleet(5)
	r.svc.live = r.live
	r.hours(300)
	if st := r.svc.Status(); st.Machines != 5 {
		t.Fatalf("want 5, got %+v", st)
	}
}

func TestPercentileCountsMissingHoursAsZero(t *testing.T) {
	if got := percentile95(nil); got != 0 {
		t.Fatal(got)
	}
	full := make([]int, 720)
	for i := range full {
		full[i] = i + 1
	}
	if got := percentile95(full); got != 684 {
		t.Fatalf("nearest-rank p95 of 1..720 = %d", got)
	}
	if got := percentile95(full[:100]); got != 64 {
		t.Fatalf("100 samples padded to 720 = %d", got)
	}
}

// leased boots r on a license key the fake server leases as k.
func leased(t *testing.T, l live, k Key) *rig {
	r, f := newLeaseRig(t, l)
	f.reply = func(lr licenseserver.Request) (int, any) {
		k.Installation, k.LeaseUntil = lr.InstallationID, r.clock.Now().Add(7*24*time.Hour)
		if k.Expires.Before(k.LeaseUntil) {
			k.LeaseUntil = k.Expires
		}
		return 200, f.lease(k)
	}
	r.boot("rwlic_test")
	r.svc.renewIfDue(context.Background())
	return r
}

func TestValidKeyIsLicensedAndSized(t *testing.T) {
	exp := time.Date(2027, 11, 1, 0, 0, 0, 0, time.UTC)
	r := leased(t, fleet(11), Key{Licensee: "Acme", Machines: 50, Expires: exp, Kind: KindPro})
	r.hours(48)
	st := r.svc.Status()
	if st.Kind != KindPro || st.Licensee != "Acme" || st.Limit != 50 || !st.ExpiresAt.Equal(exp) || st.Over() || !st.Licensed() {
		t.Fatalf("got %+v", st)
	}
	r.live = fleet(60)
	r.svc.live = r.live
	r.hours(48)
	if st := r.svc.Status(); !st.Over() || st.Machines != 60 {
		t.Fatalf("60 machines on a 50-machine key: want over, got %+v", st)
	}
}

func TestUnlimitedKeyIsNeverOver(t *testing.T) {
	r := leased(t, fleet(500), Key{Licensee: "Uni", Expires: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Kind: KindNonCommercial})
	r.hours(48)
	if st := r.svc.Status(); st.Limit != 0 || st.Machines != 500 || st.Over() {
		t.Fatalf("got %+v", st)
	}
}

func TestExpiringPaidKeyWarnsOnceADay(t *testing.T) {
	var logs strings.Builder
	r := leased(t, fleet(1), Key{Licensee: "Acme", Expires: time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC), Kind: KindPro})
	r.svc.logger = slog.New(slog.NewTextHandler(&logs, nil))
	r.hours(48)
	if n := strings.Count(logs.String(), "expires soon"); n != 2 {
		t.Fatalf("want one warning a day over two days, got %d:\n%s", n, logs.String())
	}

	logs.Reset()
	r = leased(t, fleet(1), Key{Licensee: "Acme", Expires: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Kind: KindPro})
	r.svc.logger = slog.New(slog.NewTextHandler(&logs, nil))
	r.hours(48)
	if strings.Contains(logs.String(), "expires soon") {
		t.Fatalf("a key a month out warned:\n%s", logs.String())
	}
}

func TestExpiredKeyFallsBackToCommunityKeepingTheMeter(t *testing.T) {
	r := leased(t, fleet(11), Key{Licensee: "Acme", Machines: 50, Expires: time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC), Kind: KindPro})
	r.hours(40)
	if st := r.svc.Status(); st.Kind != KindPro || !st.Licensed() {
		t.Fatalf("before expiry: %+v", st)
	}
	r.hours(24) // past Nov 3
	st := r.svc.Status()
	if st.Kind != KindCommunity || st.Licensee != "" || st.Limit != 0 || st.Machines != 11 || st.Licensed() {
		t.Fatalf("after expiry: %+v", st)
	}
	if len(r.store.samples) != 64 {
		t.Fatalf("samples kept across expiry: %d", len(r.store.samples))
	}
}

func TestParseLeaseRejectsTamperingAndJunk(t *testing.T) {
	f := newFakeServer(t)
	until := time.Now().Add(time.Hour)
	lease := f.lease(Key{Licensee: "Acme", Machines: 50, Expires: until, Kind: KindPro, Installation: "i", LeaseUntil: until})["lease"]
	if _, err := ParseLease(lease); err != nil {
		t.Fatal(err)
	}
	payload, sig, _ := strings.Cut(lease, ".")
	forged, _ := json.Marshal(Key{Licensee: "Acme", Machines: 5000, Expires: until, Kind: KindPro, Installation: "i", LeaseUntil: until})
	for _, bad := range []string{"", "junk", payload + ".AAAA", base64.RawURLEncoding.EncodeToString(forged) + "." + sig} {
		if _, err := ParseLease(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	// Anything but an rwlic_ key, an offline key included, runs as Community.
	r := newRig(t, payload+"."+sig, fleet(1))
	if st := r.svc.Status(); st.Kind != KindCommunity || st.Limit != 0 || st.Online {
		t.Fatalf("invalid key: %+v", st)
	}
}

func TestSamplesOnTheClockHour(t *testing.T) {
	for at, want := range map[string]time.Duration{"00:00": time.Hour, "00:05": 55 * time.Minute, "13:59": time.Minute} {
		now, _ := time.Parse("15:04", at)
		if got := untilNextHour(now.Add(17 * time.Second)); got != want-17*time.Second {
			t.Errorf("%s: %v", at, got)
		}
	}
}
