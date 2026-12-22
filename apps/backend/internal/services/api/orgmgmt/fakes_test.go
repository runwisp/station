package orgmgmt

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/platformfake"
)

// fakeRepo is a map-backed Repo. RunInTx is a no-op (no real isolation), which
// is fine for service-level tests.
type fakeRepo struct {
	*platformfake.Repo
	// beforeTx, when set, runs at the start of RunInTx: a write another
	// request commits while this one is between its checks and its tx.
	beforeTx func()
}

func (r *fakeRepo) RunInTx(_ context.Context, fn func(Repo) error) error {
	if r.beforeTx != nil {
		r.beforeTx()
	}
	return fn(r)
}

func (r *fakeRepo) orgsNamed(name string) []domain.Organization {
	return slices.DeleteFunc(slices.Collect(maps.Values(r.Orgs)), func(o domain.Organization) bool { return o.Name != name })
}

// activeOrgs lists the provisioned orgs userID is an active member of.
func (r *fakeRepo) activeOrgs(userID string) []domain.Organization {
	orgs, _ := r.ListUserOrgPage(context.Background(), userID, "", "", "", math.MaxInt)
	return slices.DeleteFunc(orgs, func(o domain.Organization) bool { return o.Status != domain.OrgActive })
}

// fakeSender records calls and stores tokens in fakeRepo.Verifications via the
// real magiclink token flow. We cheat: use a real magiclink.Sender with a tiny
// in-memory verifications repo, then pull tokens out.
type fakeSender struct {
	mu       sync.Mutex
	last     string
	emailed  bool // true: report a successful email send instead of ErrEmailDisabled
	delegate *magiclink.Sender
}

func newFakeSender(repo *fakeRepo, clock timex.Clock) *fakeSender {
	cfg := config.AuthConfig{SecretKey: "test", InviteTTL: 24 * time.Hour}
	delegate := magiclink.NewSender(repo, config.SMTPConfig{}, cfg, clock)
	return &fakeSender{delegate: delegate}
}

func (s *fakeSender) SendOrgInvite(ctx context.Context, orgID, orgName, email, dashURL string, loc *time.Location) (string, error) {
	// Pass dashURL="" so the delegate skips SMTP; it persists the token and
	// reports ErrEmailDisabled, which is what an SMTP-less deployment sees.
	tok, err := s.delegate.SendOrgInvite(ctx, orgID, orgName, email, "", loc)
	if err != nil && !errors.Is(err, magiclink.ErrEmailDisabled) {
		return "", err
	}
	s.mu.Lock()
	s.last = tok
	s.mu.Unlock()
	if s.emailed {
		return tok, nil // pretend SMTP delivered it
	}
	return tok, err
}

func (s *fakeSender) RevokeOrgInvite(ctx context.Context, orgID, email string) error {
	return s.delegate.RevokeOrgInvite(ctx, orgID, email)
}

func (s *fakeSender) ReissueOrgInvite(ctx context.Context, orgID, email string) (string, error) {
	return s.delegate.ReissueOrgInvite(ctx, orgID, email)
}

func (s *fakeSender) VerifyTokenForIdentifier(identifier, fullToken string, expiresAt, now time.Time) error {
	return s.delegate.VerifyTokenForIdentifier(identifier, fullToken, expiresAt, now)
}

func (s *fakeSender) lastToken() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// fakeProvisioner records provisioning calls.
type fakeProvisioner struct {
	mu    sync.Mutex
	calls []string
	err   error
}

func (p *fakeProvisioner) ProvisionOrg(_ context.Context, orgID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, orgID)
	return p.err
}

// helpers ----------------------------------------------------------------

type fixture struct {
	svc         *Service
	repo        *fakeRepo
	sender      *fakeSender
	sessions    *testutil.Sessions
	provisioner *fakeProvisioner
	clock       timex.Clock
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := &fakeRepo{Repo: platformfake.New()}
	clock := timex.System()
	sender := newFakeSender(repo, clock)
	sessions := testutil.NewSessions(nil)
	repo.Sessions = sessions
	provisioner := &fakeProvisioner{}
	cfg := config.AuthConfig{SecretKey: "test", InviteTTL: 24 * time.Hour}
	svc := New(repo, sessions, sender, provisioner, nil, clock, cfg, dashurl.New("https://dash.local", nil, nil), nil)
	svc.SetLicense(&testutil.License{Kind: "pro"})
	return &fixture{svc: svc, repo: repo, sender: sender, sessions: sessions, provisioner: provisioner, clock: clock}
}

// fresh returns the stored copy of sess: CreateOrg and AcceptInvite rewrite
// the session's org and permissions in the store, not the caller's copy.
func (f *fixture) fresh(sess core.Session) core.Session {
	return f.sessions.All()[sess.ID]
}

func (f *fixture) signupUser(email, name string) (core.Session, domain.User) {
	uid := "u-" + email
	verifiedAt := time.Unix(0, 0).UTC()
	user := domain.User{ID: uid, Name: name, Email: email, EmailVerifiedAt: &verifiedAt}
	_, _ = f.repo.InsertUser(context.Background(), user)
	sid, _ := f.sessions.Create(context.Background(), user, "", "1.2.3.4", "ua", nil)
	sess, _, _ := f.sessions.Lookup(context.Background(), sid)
	return sess, user
}

// addOwner inserts an active member "<uid>-member" holding the Owner role and
// returns a session for them.
func (f *fixture) addOwner(t *testing.T, orgID, uid string) core.Session {
	t.Helper()
	if _, err := f.repo.InsertMember(context.Background(), domain.Member{
		ID:          uid + "-member",
		OrgID:       orgID,
		UserID:      &uid,
		Roles:       []string{f.roleID(t, orgID, "Owner")},
		Permissions: []string{},
		Status:      domain.MemberActive,
	}); err != nil {
		t.Fatalf("InsertMember: %v", err)
	}
	return core.Session{ID: uid + ".s", UserID: uid, ActiveOrgID: orgID, Permissions: []string{"*"}}
}

func (f *fixture) roleID(t *testing.T, orgID, name string) string {
	t.Helper()
	roles, _ := f.repo.GetRolesByOrgID(context.Background(), orgID)
	for _, r := range roles {
		if r.Name == name {
			return r.ID
		}
	}
	t.Fatalf("role %q missing", name)
	return ""
}
