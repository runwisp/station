// Package platformfake holds an in-memory platform repository that the tests of
// the auth and org services and of the HTTP handlers over them share. It imports
// none of them, so each adds the methods naming its own types.
package platformfake

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil"
)

// Repo is the platform tables as maps by row ID. Lists come back in ID order
// where the queries leave the order open. A test touching a field while
// requests run holds the lock.
type Repo struct {
	sync.Mutex
	Users         map[string]domain.User
	Orgs          map[string]domain.Organization
	Members       map[string]domain.Member
	Roles         map[string]domain.Role
	Verifications map[string]domain.Verification
	APITokens     map[string]domain.APIToken
	TwoFactor     map[string]TwoFactor // by user
	// OIDCCheckedAt marks a user linked to single sign-on, with when the
	// provider last vouched for them (nil: it refused).
	OIDCCheckedAt map[string]*time.Time
	// Operator is the user InstallationOperator reports: the first gated insert.
	Operator string
	// Sessions, when set, is the session table the real repo also writes.
	Sessions *testutil.Sessions
}

// New returns an empty Repo.
func New() *Repo {
	return &Repo{
		Users:         map[string]domain.User{},
		Orgs:          map[string]domain.Organization{},
		Members:       map[string]domain.Member{},
		Roles:         map[string]domain.Role{},
		Verifications: map[string]domain.Verification{},
		APITokens:     map[string]domain.APIToken{},
		TwoFactor:     map[string]TwoFactor{},
		OIDCCheckedAt: map[string]*time.Time{},
	}
}

func get[V any](r *Repo, table map[string]V, id string) (V, error) {
	r.Lock()
	defer r.Unlock()
	v, ok := table[id]
	if !ok {
		return v, core.ErrNotFound
	}
	return v, nil
}

func insert[V any](r *Repo, table map[string]V, id string, v V) (V, error) {
	r.Lock()
	defer r.Unlock()
	table[id] = v
	return v, nil
}

// update rewrites the row with id through edit.
func update[V any](r *Repo, table map[string]V, id string, edit func(*V)) error {
	r.Lock()
	defer r.Unlock()
	v, ok := table[id]
	if !ok {
		return core.ErrNotFound
	}
	edit(&v)
	table[id] = v
	return nil
}

// replace overwrites the row with id, which must exist.
func replace[V any](r *Repo, table map[string]V, id string, v V) (V, error) {
	if err := update(r, table, id, func(old *V) { *old = v }); err != nil {
		var zero V
		return zero, err
	}
	return v, nil
}

// remove deletes the rows matching where.
func remove[V any](r *Repo, table map[string]V, where func(V) bool) error {
	r.Lock()
	defer r.Unlock()
	maps.DeleteFunc(table, func(_ string, v V) bool { return where(v) })
	return nil
}

// list returns the rows matching where, in ID order.
func list[V any](r *Repo, table map[string]V, where func(V) bool) []V {
	r.Lock()
	defer r.Unlock()
	var out []V
	for _, id := range slices.Sorted(maps.Keys(table)) {
		if v := table[id]; where(v) {
			out = append(out, v)
		}
	}
	return out
}

func first[V any](r *Repo, table map[string]V, where func(V) bool) (V, error) {
	if rows := list(r, table, where); len(rows) > 0 {
		return rows[0], nil
	}
	var zero V
	return zero, core.ErrNotFound
}

func page[V any](rows []V, limit int) []V { return rows[:min(len(rows), limit)] }

// ---------- organizations ----------

func (r *Repo) InsertOrganization(_ context.Context, o domain.Organization) (domain.Organization, error) {
	return insert(r, r.Orgs, o.ID, o)
}

func (r *Repo) GetOrganizationByID(_ context.Context, id string) (domain.Organization, error) {
	return get(r, r.Orgs, id)
}

func (r *Repo) UpdateOrganization(_ context.Context, o domain.Organization) (domain.Organization, error) {
	return replace(r, r.Orgs, o.ID, o)
}

func (r *Repo) SetOrganizationStatus(_ context.Context, id string, status domain.OrgStatus, updatedAt time.Time) error {
	return update(r, r.Orgs, id, func(o *domain.Organization) { o.Status, o.UpdatedAt = status, updatedAt })
}

// userOrgs returns the orgs userID is an active member of.
func (r *Repo) userOrgs(userID string) []domain.Organization {
	var out []domain.Organization
	for _, m := range r.membersOf(userID) {
		if o, err := get(r, r.Orgs, m.OrgID); err == nil && m.Status == domain.MemberActive {
			out = append(out, o)
		}
	}
	return out
}

func (r *Repo) FindProvisioningOrganization(_ context.Context, name, userID string) (domain.Organization, error) {
	for _, o := range r.userOrgs(userID) {
		if o.Name == name && o.Status == domain.OrgProvisioning {
			return o, nil
		}
	}
	return domain.Organization{}, core.ErrNotFound
}

func (r *Repo) ListUserOrgPage(_ context.Context, userID, q, afterName, afterID string, limit int) ([]domain.Organization, error) {
	out := slices.DeleteFunc(r.userOrgs(userID), func(o domain.Organization) bool {
		return o.Status != domain.OrgActive || !strings.Contains(strings.ToLower(o.Name), strings.ToLower(q)) ||
			o.Name < afterName || (o.Name == afterName && o.ID <= afterID)
	})
	slices.SortFunc(out, func(a, b domain.Organization) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return page(out, limit), nil
}

func (r *Repo) CountUserOrgs(ctx context.Context, userID, q string, limit int) (int, error) {
	rows, err := r.ListUserOrgPage(ctx, userID, q, "", "", limit)
	return len(rows), err
}

// ---------- sessions ----------

func (r *Repo) ClearSessionPermissionsForOrg(ctx context.Context, userID, orgID string) error {
	return r.RefreshSessionPermissionsForOrg(ctx, userID, orgID, nil)
}

func (r *Repo) RefreshSessionPermissionsForOrg(ctx context.Context, userID, orgID string, perms []string) error {
	if r.Sessions == nil {
		return nil
	}
	return r.Sessions.RefreshPermissionsForOrg(ctx, userID, orgID, perms)
}

// ---------- verifications ----------

func (r *Repo) InsertVerification(_ context.Context, v domain.Verification) (domain.Verification, error) {
	return insert(r, r.Verifications, v.ID, v)
}

func (r *Repo) GetVerificationByValue(_ context.Context, identifier, value string, now time.Time) (domain.Verification, error) {
	return first(r, r.Verifications, func(v domain.Verification) bool {
		return v.Identifier == identifier && v.Value == value && v.ExpiresAt.After(now)
	})
}

func (r *Repo) GetVerificationByValueHash(_ context.Context, hash string, now time.Time) (domain.Verification, error) {
	return first(r, r.Verifications, func(v domain.Verification) bool { return v.Value == hash && v.ExpiresAt.After(now) })
}

func (r *Repo) GetLiveVerificationByIdentifier(_ context.Context, identifier string, now time.Time) (domain.Verification, error) {
	return first(r, r.Verifications, func(v domain.Verification) bool {
		return v.Identifier == identifier && v.ExpiresAt.After(now)
	})
}

func (r *Repo) DeleteVerification(_ context.Context, id string) error {
	return remove(r, r.Verifications, func(v domain.Verification) bool { return v.ID == id })
}

func (r *Repo) DeleteVerificationsByIdentifier(_ context.Context, identifier string) error {
	return remove(r, r.Verifications, func(v domain.Verification) bool { return v.Identifier == identifier })
}

func (r *Repo) DeleteExpiredVerifications(_ context.Context, now time.Time) error {
	return remove(r, r.Verifications, func(v domain.Verification) bool { return !v.ExpiresAt.After(now) })
}
