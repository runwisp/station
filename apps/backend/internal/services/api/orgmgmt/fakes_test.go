package orgmgmt

import (
	"context"
	"errors"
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
)

// fakeSender records calls and stores tokens in fakeRepo.verifications via the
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
	delegate := magiclink.NewSender(verifAdapter{repo: repo}, config.SMTPConfig{}, cfg, clock)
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

// verifAdapter bridges fakeRepo to magiclink.VerificationRepo.
type verifAdapter struct {
	repo *fakeRepo
}

func (a verifAdapter) InsertVerification(_ context.Context, v domain.Verification) (domain.Verification, error) {
	a.repo.mu.Lock()
	defer a.repo.mu.Unlock()
	a.repo.verifications[v.ID] = v
	return v, nil
}

func (a verifAdapter) GetVerificationByValue(_ context.Context, identifier, value string, now time.Time) (domain.Verification, error) {
	a.repo.mu.Lock()
	defer a.repo.mu.Unlock()
	for _, v := range a.repo.verifications {
		if v.Identifier == identifier && v.Value == value && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, core.ErrNotFound
}

func (a verifAdapter) DeleteVerification(_ context.Context, id string) error {
	a.repo.mu.Lock()
	defer a.repo.mu.Unlock()
	delete(a.repo.verifications, id)
	return nil
}

func (a verifAdapter) DeleteVerificationsByIdentifier(_ context.Context, identifier string) error {
	a.repo.mu.Lock()
	defer a.repo.mu.Unlock()
	for id, v := range a.repo.verifications {
		if v.Identifier == identifier {
			delete(a.repo.verifications, id)
		}
	}
	return nil
}

func (a verifAdapter) DeleteExpiredVerifications(_ context.Context, now time.Time) error {
	a.repo.mu.Lock()
	defer a.repo.mu.Unlock()
	for id, v := range a.repo.verifications {
		if !v.ExpiresAt.After(now) {
			delete(a.repo.verifications, id)
		}
	}
	return nil
}

// fakeSessions is a minimal in-memory SessionStore.
type fakeSessions struct {
	mu   sync.Mutex
	byID map[string]core.Session
	seq  int
}

func newFakeSessions() *fakeSessions { return &fakeSessions{byID: map[string]core.Session{}} }

func (s *fakeSessions) Create(_ context.Context, u domain.User, orgID, ip, ua string, perms []string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	id := u.ID + ".s"
	s.byID[id] = core.Session{ID: id, UserID: u.ID, ActiveOrgID: orgID, Permissions: perms}
	return id, nil
}

func (s *fakeSessions) Lookup(_ context.Context, id string) (core.Session, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byID[id]
	return v, ok, nil
}

func (s *fakeSessions) Revoke(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
	return nil
}

func (s *fakeSessions) RevokeAllForUser(_ context.Context, uid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.byID {
		if v.UserID == uid {
			delete(s.byID, k)
		}
	}
	return nil
}

func (s *fakeSessions) RefreshPermissions(_ context.Context, _ string, _ []string) error { return nil }

func (s *fakeSessions) RefreshPermissionsForOrg(_ context.Context, userID, orgID string, perms []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.byID {
		if v.UserID == userID && v.ActiveOrgID == orgID {
			v.Permissions = append([]string(nil), perms...)
			s.byID[k] = v
		}
	}
	return nil
}

func (s *fakeSessions) UpdateActiveOrg(_ context.Context, id, orgID string, perms []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byID[id]
	if !ok {
		return errors.New("session not found")
	}
	v.ActiveOrgID = orgID
	v.Permissions = append([]string(nil), perms...)
	s.byID[id] = v
	return nil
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
	sessions    *fakeSessions
	provisioner *fakeProvisioner
	clock       timex.Clock
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	repo := newFakeRepo()
	clock := timex.System()
	sender := newFakeSender(repo, clock)
	sessions := newFakeSessions()
	repo.sessions = sessions
	provisioner := &fakeProvisioner{}
	cfg := config.AuthConfig{SecretKey: "test", InviteTTL: 24 * time.Hour}
	svc := New(repo, sessions, sender, provisioner, nil, clock, cfg, dashurl.New("https://dash.local", nil, nil), nil)
	svc.SetLicense(&testutil.License{Kind: "pro"})
	return &fixture{svc: svc, repo: repo, sender: sender, sessions: sessions, provisioner: provisioner, clock: clock}
}

// fresh returns the stored copy of sess: CreateOrg and AcceptInvite rewrite
// the session's org and permissions in the store, not the caller's copy.
func (f *fixture) fresh(sess core.Session) core.Session {
	f.sessions.mu.Lock()
	defer f.sessions.mu.Unlock()
	return f.sessions.byID[sess.ID]
}

func (f *fixture) signupUser(email, name string) (core.Session, domain.User) {
	uid := "u-" + email
	verifiedAt := time.Unix(0, 0).UTC()
	user := domain.User{ID: uid, Name: name, Email: email, EmailVerifiedAt: &verifiedAt}
	f.repo.addUser(user)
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
