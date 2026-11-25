package licensing

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/licenseserver"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// fakeServer is a license server that answers with reply, an HTTP status
// and body as the real server sends them.
type fakeServer struct {
	t     *testing.T
	priv  ed25519.PrivateKey
	reply func(req licenseserver.Request) (int, any)
	got   []licenseserver.Request
}

func newFakeServer(t *testing.T) *fakeServer {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	old := leaseKey
	leaseKey = pub
	t.Cleanup(func() { leaseKey = old })
	return &fakeServer{t: t, priv: priv}
}

func (f *fakeServer) Lease(_ context.Context, r licenseserver.Request) (licenseserver.Reply, error) {
	f.got = append(f.got, r)
	code, body := f.reply(r)
	raw, _ := json.Marshal(body)
	var out licenseserver.Reply
	_ = json.Unmarshal(raw, &out)
	switch {
	case code == 200:
		return licenseserver.Reply{Lease: out.Lease}, nil
	case (code == 403 || code == 409) && out.Reason != "":
		return out, nil
	}
	return licenseserver.Reply{}, fmt.Errorf("license server: HTTP %d", code)
}

func (f *fakeServer) lease(k Key) map[string]string {
	payload, _ := json.Marshal(k)
	return map[string]string{"lease": base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(f.priv, payload))}
}

// grant leases an Early Access key for 7 days from now.
func (f *fakeServer) grant(now func() time.Time) func(licenseserver.Request) (int, any) {
	return func(lr licenseserver.Request) (int, any) {
		until := now().Add(7 * 24 * time.Hour)
		return 200, f.lease(Key{Licensee: "Acme", Kind: KindEarlyAccess, Expires: until, Installation: lr.InstallationID, LeaseUntil: until})
	}
}

func newLeaseRig(t *testing.T, l live) (*rig, *fakeServer) {
	f := newFakeServer(t)
	r := &rig{t: t, clock: timex.NewFakeAt(time.Date(2026, 11, 1, 0, 30, 0, 0, time.UTC)), store: newMemStore(), live: l, server: f}
	f.reply = f.grant(r.clock.Now)
	r.boot("")
	return r, f
}

func TestOnlineKeyLeasesAndLapsesAfterAWeekOffline(t *testing.T) {
	r, f := newLeaseRig(t, fleet(30))
	r.store.users = 7
	if err := r.svc.SetKey(context.Background(), "rwlic_abc"); err != nil {
		t.Fatal(err)
	}
	st := r.svc.Status()
	if st.Kind != KindEarlyAccess || st.Limit != 0 || !st.Online || st.KeySource != "settings" || st.LeaseUntil == nil {
		t.Fatalf("leased: %+v", st)
	}
	if lr := f.got[0]; lr.Key != "rwlic_abc" || lr.InstallationID != "inst-1" || lr.Version != "v0.2.0" || lr.Users != 7 || lr.Move {
		t.Fatalf("request %+v", lr)
	}

	// The lease survives a restart without the server.
	f.reply = func(licenseserver.Request) (int, any) { return 503, map[string]string{} }
	r.boot("")
	if st := r.svc.Status(); st.Kind != KindEarlyAccess {
		t.Fatalf("after restart: %+v", st)
	}
	r.svc.renewIfDue(context.Background()) // not due yet
	if len(f.got) != 1 {
		t.Fatalf("renewed early: %d requests", len(f.got))
	}

	r.hours(6*24 + 23)
	if st := r.svc.Status(); st.Kind != KindEarlyAccess || st.RenewError == "" {
		t.Fatalf("server down for 6 days: %+v", st)
	}
	r.hours(2)
	if st := r.svc.Status(); st.Kind != KindCommunity || st.Licensed() {
		t.Fatalf("past the lease: %+v", st)
	}

	f.reply = f.grant(r.clock.Now)
	r.hours(1)
	if st := r.svc.Status(); st.Kind != KindEarlyAccess || st.RenewError != "" || !st.Licensed() {
		t.Fatalf("server back: %+v", st)
	}
}

func TestMovedKeyDropsTheLeaseAtOnce(t *testing.T) {
	r, f := newLeaseRig(t, fleet(1))
	if err := r.svc.SetKey(context.Background(), "rwlic_abc"); err != nil {
		t.Fatal(err)
	}
	f.reply = func(licenseserver.Request) (int, any) { return 409, map[string]string{"reason": "moved"} }
	r.hours(24)
	if st := r.svc.Status(); st.Kind != KindCommunity || st.LeaseUntil != nil || !strings.Contains(st.RenewError, "moved") {
		t.Fatalf("moved: %+v", st)
	}
	if r.store.lease.Lease != "" || r.store.lease.Key != "rwlic_abc" {
		t.Fatalf("stored %+v", r.store.lease)
	}
}

func TestKeyInUseElsewhereIsKeptUntilMoved(t *testing.T) {
	r, f := newLeaseRig(t, fleet(1))
	grant := f.reply
	f.reply = func(lr licenseserver.Request) (int, any) {
		if lr.Move {
			return grant(lr)
		}
		return 409, map[string]string{"reason": "in_use", "lastSeen": "2026-10-31T00:00:00Z"}
	}
	if err := r.svc.SetKey(context.Background(), "rwlic_abc"); err != nil {
		t.Fatal(err)
	}
	if st := r.svc.Status(); st.Kind != KindCommunity || !st.InUseElsewhere || !strings.Contains(st.RenewError, "2026-10-31") {
		t.Fatalf("in use: %+v", st)
	}
	if err := r.svc.Move(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := r.svc.Status(); st.Kind != KindEarlyAccess || st.InUseElsewhere {
		t.Fatalf("moved here: %+v", st)
	}
}

func TestRefusedKeyLeavesTheCurrentOneInForce(t *testing.T) {
	r, f := newLeaseRig(t, fleet(1))
	if err := r.svc.SetKey(context.Background(), "rwlic_good"); err != nil {
		t.Fatal(err)
	}
	f.reply = func(licenseserver.Request) (int, any) { return 403, map[string]string{"reason": "unknown"} }
	if err := r.svc.SetKey(context.Background(), "rwlic_typo"); err == nil || !strings.Contains(err.Error(), "doesn't know") {
		t.Fatalf("want refusal, got %v", err)
	}
	f.reply = func(licenseserver.Request) (int, any) { return 503, map[string]string{} }
	if err := r.svc.SetKey(context.Background(), "rwlic_typo"); err == nil {
		t.Fatal("an unchecked key is not kept")
	}
	if st := r.svc.Status(); st.Kind != KindEarlyAccess || r.store.lease.Key != "rwlic_good" {
		t.Fatalf("the good key stays: %+v %+v", st, r.store.lease)
	}
	if err := r.svc.SetKey(context.Background(), "not-a-key"); err == nil {
		t.Fatal("a key without rwlic_ is refused")
	}
	if err := r.svc.SetKey(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if st := r.svc.Status(); st.Kind != KindCommunity || st.KeySource != "" || r.store.lease != (core.LicenseLease{}) {
		t.Fatalf("removed: %+v %+v", st, r.store.lease)
	}
}

func TestEnvKeyCantBeChangedFromTheDashboard(t *testing.T) {
	r, _ := newLeaseRig(t, fleet(1))
	r.boot("rwlic_env")
	r.svc.renewIfDue(context.Background())
	if st := r.svc.Status(); st.Kind != KindEarlyAccess || st.KeySource != "env" {
		t.Fatalf("env key: %+v", st)
	}
	if err := r.svc.SetKey(context.Background(), ""); err != ErrKeySetByEnv {
		t.Fatal(err)
	}
}

func TestLeaseForAnotherInstallationIsRejected(t *testing.T) {
	r, f := newLeaseRig(t, fleet(1))
	f.reply = func(licenseserver.Request) (int, any) {
		until := r.clock.Now().Add(time.Hour)
		return 200, f.lease(Key{Licensee: "Acme", Kind: KindEarlyAccess, Expires: until, Installation: "other", LeaseUntil: until})
	}
	if err := r.svc.SetKey(context.Background(), "rwlic_abc"); err == nil {
		t.Fatal("want error")
	}
}

// TestLeaseFromTheLicenseServer verifies a lease the license server signed with
// a throwaway key, so the two sides agree on the encoding.
func TestLeaseFromTheLicenseServer(t *testing.T) {
	const (
		pub   = "d+LtndGJ2GrNUwJ7snuurMzFZMuypFamMVV2br1atB4="
		lease = "eyJsaWNlbnNlZSI6IkFjbWUiLCJtYWNoaW5lcyI6NTAsInVzZXJzIjowLCJleHBpcmVzIjoiMjAyNy0xMS0xNlQwMDowMDowMC4wMDBaIiwia2luZCI6ImVhcmx5X2FjY2VzcyIsImluc3RhbGxhdGlvbiI6Imluc3QtYSIsImxlYXNlVW50aWwiOiIyMDI2LTExLTIzVDEyOjAwOjAwLjAwMFoiLCJlYXJseUFjY2Vzc1VudGlsIjoiMjAyNy0wMi0wNFQxMjowMDowMC4wMDBaIn0.L9vwDjkzDm8d6zLKrScV0XN6_MJei8U2zzp-xGbperG6Vn8W1Co7AmHjiHOE-urAisGBYiL3ZYqu8Dqt05IFDg"
	)
	old := leaseKey
	leaseKey = mustPublicKey(pub)
	t.Cleanup(func() { leaseKey = old })

	k, err := ParseLease(lease)
	if err != nil {
		t.Fatal(err)
	}
	earlyAccessUntil := time.Date(2027, 2, 4, 12, 0, 0, 0, time.UTC)
	want := Key{
		Licensee: "Acme", Machines: 50, Kind: KindEarlyAccess, Installation: "inst-a",
		Expires:          time.Date(2027, 11, 16, 0, 0, 0, 0, time.UTC),
		LeaseUntil:       time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC),
		EarlyAccessUntil: &earlyAccessUntil,
	}
	if fmt.Sprint(k) != fmt.Sprint(want) || !k.EarlyAccessUntil.Equal(earlyAccessUntil) {
		t.Fatalf("got %+v\nwant %+v", k, want)
	}
}
