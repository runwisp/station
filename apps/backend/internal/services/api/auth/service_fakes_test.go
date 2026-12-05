package authsvc

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// fakeRepo is an in-memory implementation of authsvc.Repo.
type fakeRepo struct {
	users            map[string]domain.User
	usersByEmail     map[string]string // email -> id
	orgs             map[string]domain.Organization
	members          map[string][]domain.Member // userID -> memberships
	rolesByOrg       map[string][]domain.Role
	verifications    map[string]domain.Verification // id -> row
	apiTokensRevoked []string
	operator         string
	// oidcCheckedAt: when the provider last vouched for each user (nil
	// value: it refused).
	oidcCheckedAt map[string]*time.Time
	// sessions, when set, is the session table TakeOverUserOIDC clears.
	sessions *fakeSessions
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		users:         map[string]domain.User{},
		usersByEmail:  map[string]string{},
		orgs:          map[string]domain.Organization{},
		members:       map[string][]domain.Member{},
		rolesByOrg:    map[string][]domain.Role{},
		verifications: map[string]domain.Verification{},
	}
}

// errNotFound is the real repos' not-found sentinel.
var errNotFound = core.ErrNotFound

func (f *fakeRepo) InsertUser(_ context.Context, u domain.User) (domain.User, error) {
	if _, ok := f.usersByEmail[u.Email]; ok {
		return domain.User{}, errors.New("duplicate email")
	}
	f.users[u.ID] = u
	f.usersByEmail[u.Email] = u.ID
	return u, nil
}

func (f *fakeRepo) InsertUserGated(ctx context.Context, u domain.User, gate func(int64) error) (domain.User, error) {
	n := len(f.users)
	if err := gate(int64(n)); err != nil {
		return domain.User{}, err
	}
	created, err := f.InsertUser(ctx, u)
	if err == nil && n == 0 {
		f.operator = created.ID
	}
	return created, err
}

func (f *fakeRepo) InstallationOperator(context.Context) (string, error) { return f.operator, nil }

func (f *fakeRepo) SetUserLastActiveOrg(_ context.Context, userID, orgID string) error {
	u := f.users[userID]
	u.LastActiveOrgID = orgID
	f.users[userID] = u
	return nil
}

func (f *fakeRepo) GetUserByID(_ context.Context, id string) (domain.User, error) {
	u, ok := f.users[id]
	if !ok {
		return domain.User{}, errNotFound
	}
	return u, nil
}

func (f *fakeRepo) GetUserByEmail(_ context.Context, email string) (domain.User, error) {
	id, ok := f.usersByEmail[email]
	if !ok {
		return domain.User{}, errNotFound
	}
	return f.users[id], nil
}

func (f *fakeRepo) DeleteAPITokensByCreatorAll(_ context.Context, userID string) error {
	f.apiTokensRevoked = append(f.apiTokensRevoked, userID)
	return nil
}

func (f *fakeRepo) UpdateUserPasswordHash(_ context.Context, userID, hash string) error {
	u, ok := f.users[userID]
	if !ok {
		return errNotFound
	}
	u.PasswordHash = &hash
	f.users[userID] = u
	return nil
}

func (f *fakeRepo) UpdateUserEmailVerified(_ context.Context, userID, _ string, verifiedAt time.Time) error {
	u, ok := f.users[userID]
	if !ok {
		return errNotFound
	}
	t := verifiedAt
	u.EmailVerifiedAt = &t
	f.users[userID] = u
	return nil
}

func (f *fakeRepo) UpdateUserProfile(_ context.Context, u domain.User) error {
	old, ok := f.users[u.ID]
	if !ok {
		return errNotFound
	}
	delete(f.usersByEmail, old.Email)
	f.users[u.ID] = u
	f.usersByEmail[u.Email] = u.ID
	return nil
}

func (f *fakeRepo) ListMembersByUser(_ context.Context, userID string) ([]domain.Member, error) {
	return append([]domain.Member(nil), f.members[userID]...), nil
}

func (f *fakeRepo) GetOrganizationByID(_ context.Context, id string) (domain.Organization, error) {
	o, ok := f.orgs[id]
	if !ok {
		return domain.Organization{}, errNotFound
	}
	return o, nil
}

func (f *fakeRepo) GetRolesByOrgID(_ context.Context, orgID string) ([]domain.Role, error) {
	return append([]domain.Role(nil), f.rolesByOrg[orgID]...), nil
}

func (f *fakeRepo) CountUsers(_ context.Context) (int64, error) {
	return int64(len(f.users)), nil
}

func (f *fakeRepo) GetVerificationByValueHash(_ context.Context, valuePrefix string, now time.Time) (domain.Verification, error) {
	for _, v := range f.verifications {
		if v.Value == valuePrefix && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, errNotFound
}

// fakeSender records the last call but never sends real email. The service
// sends mail from goroutines (mailLater), so the send methods lock mu; tests
// read the counters after svc.mails.Wait().
type fakeSender struct {
	mu               sync.Mutex
	verifyOK         bool
	resetCalls       int
	verifyCalls      int
	existsCalls      int
	changedFrom      []string
	verifyErr        error
	verifySendErr    error
	identifierVerify func(identifier, fullToken string, expiresAt, now time.Time) error
	resetHold        chan struct{} // when set, SendPasswordReset waits for it
}

func (s *fakeSender) VerifyPasswordReset(ctx context.Context, email, token string) error {
	return s.verify(ctx, email, token)
}

func (s *fakeSender) VerifyEmailToken(ctx context.Context, _, email, token string) error {
	return s.verify(ctx, email, token)
}

func (s *fakeSender) verify(_ context.Context, _, _ string) error {
	if !s.verifyOK {
		if s.verifyErr != nil {
			return s.verifyErr
		}
		return errors.New("fake: invalid token")
	}
	return nil
}

func (s *fakeSender) SendPasswordReset(_ context.Context, _, _ string) error {
	if s.resetHold != nil {
		<-s.resetHold
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetCalls++
	return nil
}

func (s *fakeSender) SendEmailVerification(_ context.Context, _, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifyCalls++
	return s.verifySendErr
}

func (s *fakeSender) SendAccountExists(_ context.Context, _, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.existsCalls++
	return nil
}

func (s *fakeSender) SendEmailChanged(_ context.Context, oldEmail, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.changedFrom = append(s.changedFrom, oldEmail)
	return nil
}

func (s *fakeSender) VerifyTokenForIdentifier(identifier, fullToken string, expiresAt, now time.Time) error {
	if s.identifierVerify != nil {
		return s.identifierVerify(identifier, fullToken, expiresAt, now)
	}
	return nil
}

// fakeSessions is a minimal in-memory SessionStore.
type fakeSessions struct {
	byID  map[string]core.Session
	users map[string][]string // userID -> sessionIDs
	seq   int
}

func newFakeSessions() *fakeSessions {
	return &fakeSessions{byID: map[string]core.Session{}, users: map[string][]string{}}
}

func (s *fakeSessions) Create(_ context.Context, user domain.User, orgID, ip, ua string, perms []string) (string, error) {
	s.seq++
	id := user.ID + ".s" + itoa(s.seq)
	now := time.Now().UTC()
	s.byID[id] = core.Session{
		ID:          id,
		UserID:      user.ID,
		ActiveOrgID: orgID,
		Permissions: append([]string(nil), perms...),
		IP:          ip,
		UserAgent:   ua,
		CreatedAt:   now,
		LastSeenAt:  now,
		ExpiresAt:   now.Add(30 * 24 * time.Hour),
	}
	s.users[user.ID] = append(s.users[user.ID], id)
	return id, nil
}

func (s *fakeSessions) Lookup(_ context.Context, id string) (core.Session, bool, error) {
	sess, ok := s.byID[id]
	return sess, ok, nil
}

func (s *fakeSessions) Revoke(_ context.Context, id string) error {
	if sess, ok := s.byID[id]; ok {
		delete(s.byID, id)
		ids := s.users[sess.UserID]
		out := ids[:0]
		for _, x := range ids {
			if x != id {
				out = append(out, x)
			}
		}
		s.users[sess.UserID] = out
	}
	return nil
}

func (s *fakeSessions) RevokeAllForUser(_ context.Context, userID string) error {
	for _, id := range s.users[userID] {
		delete(s.byID, id)
	}
	delete(s.users, userID)
	return nil
}

func (s *fakeSessions) RefreshPermissions(_ context.Context, userID string, perms []string) error {
	for _, id := range s.users[userID] {
		sess := s.byID[id]
		sess.Permissions = append([]string(nil), perms...)
		s.byID[id] = sess
	}
	return nil
}

func (s *fakeSessions) RefreshPermissionsForOrg(_ context.Context, userID, orgID string, perms []string) error {
	for _, id := range s.users[userID] {
		sess := s.byID[id]
		if sess.ActiveOrgID != orgID {
			continue
		}
		sess.Permissions = append([]string(nil), perms...)
		s.byID[id] = sess
	}
	return nil
}

func (s *fakeSessions) UpdateActiveOrg(_ context.Context, id, orgID string, perms []string) error {
	sess, ok := s.byID[id]
	if !ok {
		return errors.New("session not found")
	}
	sess.ActiveOrgID = orgID
	sess.Permissions = append([]string(nil), perms...)
	s.byID[id] = sess
	return nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// GetMemberByOrgUser, ListUserOrgPage and CountUserOrgs derive from
// ListMembersByUser and GetOrganizationByID, as the SQL joins them.
func (f *fakeRepo) GetMemberByOrgUser(ctx context.Context, orgID, userID string) (domain.Member, error) {
	ms, _ := f.ListMembersByUser(ctx, userID)
	for _, m := range ms {
		if m.OrgID == orgID {
			return m, nil
		}
	}
	return domain.Member{}, core.ErrNotFound
}

func (f *fakeRepo) ListUserOrgPage(ctx context.Context, userID, q, afterName, afterID string, limit int) ([]domain.Organization, error) {
	ms, _ := f.ListMembersByUser(ctx, userID)
	var out []domain.Organization
	for _, m := range ms {
		org, err := f.GetOrganizationByID(ctx, m.OrgID)
		if err != nil || m.Status != domain.MemberActive || org.Status.Gone() ||
			!strings.Contains(strings.ToLower(org.Name), strings.ToLower(q)) ||
			org.Name < afterName || (org.Name == afterName && org.ID <= afterID) {
			continue
		}
		out = append(out, org)
	}
	slices.SortFunc(out, func(a, b domain.Organization) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out[:min(len(out), limit)], nil
}

func (f *fakeRepo) CountUserOrgs(ctx context.Context, userID, q string, limit int) (int, error) {
	rows, err := f.ListUserOrgPage(ctx, userID, q, "", "", limit)
	return len(rows), err
}
