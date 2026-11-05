package authhandlers_test

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// --- minimal in-memory test doubles (mirror the ones in authsvc package) ---

type fakeRepo struct {
	users        map[string]domain.User
	usersByEmail map[string]string
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{users: map[string]domain.User{}, usersByEmail: map[string]string{}}
}

var errNF = errors.New("not found")

func (f *fakeRepo) InsertUser(_ context.Context, u domain.User) (domain.User, error) {
	if _, ok := f.usersByEmail[u.Email]; ok {
		return domain.User{}, errors.New("dup")
	}
	f.users[u.ID] = u
	f.usersByEmail[u.Email] = u.ID
	return u, nil
}

func (f *fakeRepo) InsertUserGated(ctx context.Context, u domain.User, gate func(int64) error) (domain.User, error) {
	if err := gate(int64(len(f.users))); err != nil {
		return domain.User{}, err
	}
	return f.InsertUser(ctx, u)
}

func (f *fakeRepo) GetUserByID(_ context.Context, id string) (domain.User, error) {
	u, ok := f.users[id]
	if !ok {
		return domain.User{}, errNF
	}
	return u, nil
}

func (f *fakeRepo) GetUserByEmail(_ context.Context, e string) (domain.User, error) {
	id, ok := f.usersByEmail[e]
	if !ok {
		return domain.User{}, errNF
	}
	return f.users[id], nil
}

func (f *fakeRepo) DeleteAPITokensByCreatorAll(_ context.Context, _ string) error { return nil }

func (f *fakeRepo) UpdateUserPasswordHash(_ context.Context, id, h string) error {
	u, ok := f.users[id]
	if !ok {
		return errNF
	}
	u.PasswordHash = &h
	f.users[id] = u
	return nil
}

func (f *fakeRepo) UpdateUserProfile(_ context.Context, _ domain.User) error { return nil }

func (f *fakeRepo) UpdateUserEmailVerified(_ context.Context, id, _ string, t time.Time) error {
	u, ok := f.users[id]
	if !ok {
		return errNF
	}
	v := t
	u.EmailVerifiedAt = &v
	f.users[id] = u
	return nil
}

func (f *fakeRepo) ListMembersByUser(_ context.Context, _ string) ([]domain.Member, error) {
	return nil, nil
}

func (f *fakeRepo) GetOrganizationByID(_ context.Context, _ string) (domain.Organization, error) {
	return domain.Organization{}, errNF
}

func (f *fakeRepo) GetRolesByOrgID(_ context.Context, _ string) ([]domain.Role, error) {
	return nil, nil
}

func (f *fakeRepo) CountUsers(_ context.Context) (int64, error) { return int64(len(f.users)), nil }

func (f *fakeRepo) InstallationOperator(context.Context) (string, error) { return "", nil }

func (f *fakeRepo) SetUserLastActiveOrg(context.Context, string, string) error { return nil }

func (f *fakeRepo) GetVerificationByValueHash(_ context.Context, _ string, _ time.Time) (domain.Verification, error) {
	return domain.Verification{}, errNF
}

type fakeSender struct{}

func (fakeSender) VerifyPasswordReset(_ context.Context, _, _ string) error { return nil }

func (fakeSender) VerifyEmailToken(_ context.Context, _, _, _ string) error { return nil }

func (fakeSender) SendPasswordReset(_ context.Context, _, _ string) error { return nil }

func (fakeSender) SendEmailVerification(_ context.Context, _, _, _ string) error { return nil }

func (fakeSender) SendAccountExists(_ context.Context, _, _ string) error { return nil }

func (fakeSender) SendEmailChanged(_ context.Context, _, _ string) error { return nil }

func (fakeSender) VerifyTokenForIdentifier(_, _ string, _, _ time.Time) error { return nil }

type fakeSessions struct {
	byID map[string]core.Session
	seq  int
}

func newFakeSessions() *fakeSessions { return &fakeSessions{byID: map[string]core.Session{}} }

func (s *fakeSessions) Create(_ context.Context, u domain.User, orgID, ip, ua string, perms []string) (string, error) {
	s.seq++
	id := u.ID + ".s" + itoa(s.seq)
	s.byID[id] = core.Session{
		ID:          id,
		UserID:      u.ID,
		ActiveOrgID: orgID,
		Permissions: append([]string(nil), perms...),
		ExpiresAt:   time.Now().UTC().Add(time.Hour),
	}
	return id, nil
}

func (s *fakeSessions) Lookup(_ context.Context, id string) (core.Session, bool, error) {
	v, ok := s.byID[id]
	return v, ok, nil
}

func (s *fakeSessions) Revoke(_ context.Context, id string) error { delete(s.byID, id); return nil }

func (s *fakeSessions) RevokeAllForUser(_ context.Context, uid string) error {
	for k, v := range s.byID {
		if v.UserID == uid {
			delete(s.byID, k)
		}
	}
	return nil
}

func (s *fakeSessions) RefreshPermissions(_ context.Context, _ string, _ []string) error { return nil }

func (s *fakeSessions) RefreshPermissionsForOrg(_ context.Context, _, _ string, _ []string) error {
	return nil
}

func (s *fakeSessions) UpdateActiveOrg(_ context.Context, id, orgID string, perms []string) error {
	v := s.byID[id]
	v.ActiveOrgID = orgID
	v.Permissions = perms
	s.byID[id] = v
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
