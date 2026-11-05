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

