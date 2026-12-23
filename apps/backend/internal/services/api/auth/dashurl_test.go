package authsvc

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil"
)

type memDashStore struct{ url string }

func (m *memDashStore) DashURL(context.Context) (string, error)        { return m.url, nil }
func (m *memDashStore) SetDashURL(_ context.Context, url string) error { m.url = url; return nil }

func TestDashURLLearnedOnlyFromOperator(t *testing.T) {
	dash := dashurl.New("", &memDashStore{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	repo := newFakeRepo()
	svc := New(repo, testutil.NewSessions(nil), &fakeSender{}, timex.System(),
		config.AuthConfig{SecretKey: "test"}, dash, AccessPolicy{SignupMode: config.SignupOpen})
	svc.setupToken = testSetup
	from := func(origin string) context.Context {
		return dashurl.WithRequestOrigin(context.Background(), origin)
	}

	if _, err := svc.Signup(from("https://first.example"), "a@b.c", "hunter2!", "A", "", "", "", testSetup); err != nil {
		t.Fatal(err)
	}
	if got := dash.Get(); got != "https://first.example" {
		t.Fatalf("after first signup: %q", got)
	}
	second, err := svc.Signup(from("https://second.example"), "b@b.c", "hunter2!", "B", "", "", "", testSetup)
	if err != nil {
		t.Fatal(err)
	}

	// The second account owns its own org (open signup) and signs in through
	// a forged Host: it must not repoint the dashboard URL.
	repo.Orgs["org2"] = domain.Organization{ID: "org2", Status: domain.OrgActive}
	repo.Members["m2"] = domain.Member{
		ID: "m2", OrgID: "org2", UserID: &second.User.ID, Permissions: []string{"*"}, Status: domain.MemberActive,
	}
	if _, err := svc.Login(from("https://evil.example"), "b@b.c", "hunter2!", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if got := dash.Get(); got != "https://first.example" {
		t.Fatalf("a non-operator owner sign-in changed it: %q", got)
	}

	if _, err := svc.Login(from("https://operator.example"), "a@b.c", "hunter2!", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	if got := dash.Get(); got != "https://operator.example" {
		t.Fatalf("after operator login: %q", got)
	}
}
