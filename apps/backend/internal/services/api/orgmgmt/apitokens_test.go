package orgmgmt

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func (r *fakeRepo) InsertAPIToken(_ context.Context, t domain.APIToken) (domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.apiTokens[t.ID] = t
	return t, nil
}
func (r *fakeRepo) ListAPITokensByOrg(_ context.Context, orgID string) ([]domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.APIToken
	for _, t := range r.apiTokens {
		if t.OrgID == orgID {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func (r *fakeRepo) GetAPITokenByHash(_ context.Context, hash string) (domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.apiTokens {
		if t.Hash == hash {
			return t, nil
		}
	}
	return domain.APIToken{}, core.ErrNotFound
}
func (r *fakeRepo) UserOIDCStanding(_ context.Context, userID string) (bool, *time.Time, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at, linked := r.oidcCheckedAt[userID]
	return linked, at, nil
}
func (r *fakeRepo) TouchAPITokenLastUsed(_ context.Context, id string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.apiTokens[id]
	t.LastUsedAt = &at
	r.apiTokens[id] = t
	return nil
}
func (r *fakeRepo) GetAPIToken(_ context.Context, orgID, id string) (domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.apiTokens[id]; ok && t.OrgID == orgID {
		return t, nil
	}
	return domain.APIToken{}, core.ErrNotFound
}
func (r *fakeRepo) DeleteAPIToken(_ context.Context, orgID, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.apiTokens[id]; !ok || t.OrgID != orgID {
		return core.ErrNotFound
	}
	delete(r.apiTokens, id)
	return nil
}
func (r *fakeRepo) DeleteAPITokensByCreator(_ context.Context, orgID, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, t := range r.apiTokens {
		if t.OrgID == orgID && t.CreatedBy == userID {
			delete(r.apiTokens, id)
		}
	}
	return nil
}

func (r *fakeRepo) DeleteAPITokensByOrg(_ context.Context, orgID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, t := range r.apiTokens {
		if t.OrgID == orgID {
			delete(r.apiTokens, id)
		}
	}
	return nil
}

func (r *fakeRepo) DeleteAPITokensByCreatorAll(_ context.Context, userID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, t := range r.apiTokens {
		if t.CreatedBy == userID {
			delete(r.apiTokens, id)
		}
	}
	return nil
}

func (r *fakeRepo) DeleteUser(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.usersByEmail, r.users[id].Email)
	delete(r.users, id)
	return nil
}

// Someone else's token is only revoked by a session holding all its
// permissions; one's own always.
func TestAPIToken_RevokeNeedsTokenPermissions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner, _ := f.signupUser("a@x.com", "Alice")
	owner.Permissions = []string{"tasks.*", "org.manage"}
	tok, _, err := f.svc.CreateAPIToken(ctx, owner, "org1", "deploy", []string{"tasks.run.start"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	peer, _ := f.signupUser("b@x.com", "Bob")
	peer.Permissions = []string{"tasks.read", "org.manage.tokens"}
	if err := f.svc.RevokeAPIToken(ctx, peer, "org1", tok.ID); !errors.Is(err, ErrPermissionNotHeld) {
		t.Fatalf("peer revoke err = %v, want ErrPermissionNotHeld", err)
	}
	own, _, _ := f.svc.CreateAPIToken(ctx, peer, "org1", "mine", []string{"tasks.read"}, 0)
	peer.Permissions = []string{"org.manage.tokens"}
	if err := f.svc.RevokeAPIToken(ctx, peer, "org1", own.ID); err != nil {
		t.Fatalf("own revoke: %v", err)
	}
	if err := f.svc.RevokeAPIToken(ctx, owner, "org1", tok.ID); err != nil {
		t.Fatalf("owner revoke: %v", err)
	}
}

func TestAPIToken_CreateAuthenticateRevoke(t *testing.T) {
	f := newFixture(t)
	clock := timex.NewFake()
	f.svc.clock = clock
	ctx := context.Background()
	sess, _ := f.signupUser("a@x.com", "Alice")
	sess.Permissions = []string{"tasks.*", "org.manage"}

	tok, plain, err := f.svc.CreateAPIToken(ctx, sess, "org1", "ci", []string{"tasks.read", "tasks.run"}, 30)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if tok.ExpiresAt == nil || plain == "" || tok.Hash == plain {
		t.Fatalf("bad token record: %+v plain=%q", tok, plain)
	}

	got, ok, err := f.svc.AuthenticateAPIToken(ctx, plain)
	if err != nil || !ok {
		t.Fatalf("Authenticate: ok=%v err=%v", ok, err)
	}
	if got.ActiveOrgID != "org1" || !got.APIToken || got.UserID != sess.UserID ||
		len(got.Permissions) != 2 {
		t.Fatalf("unexpected session: %+v", got)
	}

	// last_used_at is written at most once a minute.
	first := *f.repo.apiTokens[tok.ID].LastUsedAt
	clock.Advance(10 * time.Second)
	_, _, _ = f.svc.AuthenticateAPIToken(ctx, plain)
	if !f.repo.apiTokens[tok.ID].LastUsedAt.Equal(first) {
		t.Fatal("last_used_at rewritten within the throttle window")
	}
	clock.Advance(2 * time.Minute)
	_, _, _ = f.svc.AuthenticateAPIToken(ctx, plain)
	if f.repo.apiTokens[tok.ID].LastUsedAt.Equal(first) {
		t.Fatal("last_used_at not refreshed after the throttle window")
	}

	// Expired.
	clock.Advance(31 * 24 * time.Hour)
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, plain); ok {
		t.Fatal("expired token authenticated")
	}

	// Revoked, and revoking from another org is a 404.
	_, plain2, _ := f.svc.CreateAPIToken(ctx, sess, "org1", "forever", []string{"tasks.read"}, 0)
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, plain2); !ok {
		t.Fatal("never-expiring token rejected")
	}
	list, _, _, _ := f.svc.ListAPITokens(ctx, "org1", "", 50)
	var id string
	for _, l := range list {
		if l.Name == "forever" {
			id = l.ID
		}
	}
	if err := f.svc.RevokeAPIToken(ctx, sess, "other-org", id); !errors.Is(err, ErrAPITokenNotFound) {
		t.Fatalf("cross-org revoke err = %v", err)
	}
	if err := f.svc.RevokeAPIToken(ctx, sess, "org1", id); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, plain2); ok {
		t.Fatal("revoked token authenticated")
	}
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, "rwapi_nonsense"); ok {
		t.Fatal("unknown token authenticated")
	}
}

func TestAPIToken_PermissionSubset(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sess, _ := f.signupUser("a@x.com", "Alice")
	sess.Permissions = []string{"tasks.read", "tasks.run"}

	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "ok", []string{"tasks.run"}, 0); err != nil {
		t.Fatalf("subset rejected: %v", err)
	}
	for _, perms := range [][]string{{"tasks.manage"}, {"tasks.run", "org.manage"}, {"*"}, {"tasks.*"}} {
		if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", perms, 0); !errors.Is(err, ErrPermissionNotHeld) {
			t.Fatalf("perms %v: err = %v, want ErrPermissionNotHeld", perms, err)
		}
	}
	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", []string{"bogus"}, 0); !errors.Is(err, ErrInvalidPermission) {
		t.Fatalf("invalid perm err = %v", err)
	}
	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", nil, 0); !errors.Is(err, ErrInvalidPermission) {
		t.Fatalf("empty perms err = %v", err)
	}
	sess.APIToken = true
	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", []string{"tasks.run"}, 0); !errors.Is(err, ErrAPITokenCreator) {
		t.Fatalf("token-created token err = %v", err)
	}
}

// With single sign-on on, a linked user's tokens work while the provider's
// last word on them is recent, pause when it refuses or goes quiet, and
// resume once it vouches again. Unlinked users' tokens are unaffected.
func TestAPIToken_PausedWithoutRecentSSO(t *testing.T) {
	f := newFixture(t)
	clock := timex.NewFake()
	f.svc.clock = clock
	f.svc.SetSSOTokenWindow(30 * 24 * time.Hour)
	ctx := context.Background()
	sess, _ := f.signupUser("a@x.com", "Alice")
	sess.Permissions = []string{"tasks.*"}
	_, plain, err := f.svc.CreateAPIToken(ctx, sess, "org1", "ci", []string{"tasks.read"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	works := func() (bool, error) {
		_, ok, err := f.svc.AuthenticateAPIToken(ctx, plain)
		return ok, err
	}
	if ok, err := works(); !ok || err != nil {
		t.Fatalf("unlinked user's token: ok=%v err=%v", ok, err)
	}

	vouched := clock.Now()
	f.repo.mu.Lock()
	f.repo.oidcCheckedAt = map[string]*time.Time{sess.UserID: &vouched}
	f.repo.mu.Unlock()
	clock.Advance(29 * 24 * time.Hour)
	if ok, err := works(); !ok || err != nil {
		t.Fatalf("recently vouched: ok=%v err=%v", ok, err)
	}
	clock.Advance(2 * 24 * time.Hour)
	if _, err := works(); !errors.Is(err, core.ErrAPITokenPaused) {
		t.Fatalf("31 days without the provider: err=%v, want paused", err)
	}

	f.repo.mu.Lock()
	f.repo.oidcCheckedAt[sess.UserID] = nil // the provider refused
	f.repo.mu.Unlock()
	if _, err := works(); !errors.Is(err, core.ErrAPITokenPaused) {
		t.Fatalf("refused: err=%v, want paused", err)
	}
	now := clock.Now()
	f.repo.mu.Lock()
	f.repo.oidcCheckedAt[sess.UserID] = &now // signed in again
	f.repo.mu.Unlock()
	if ok, err := works(); !ok || err != nil {
		t.Fatalf("after signing in again: ok=%v err=%v", ok, err)
	}
}

func (r *fakeRepo) ListAPITokenPage(ctx context.Context, orgID, after string, limit int) ([]domain.APIToken, error) {
	all, _ := r.ListAPITokensByOrg(ctx, orgID)
	slices.SortFunc(all, func(a, b domain.APIToken) int { return strings.Compare(b.ID, a.ID) })
	var out []domain.APIToken
	for _, t := range all {
		if (after == "" || t.ID < after) && len(out) < limit {
			out = append(out, t)
		}
	}
	return out, nil
}
func (r *fakeRepo) CountAPITokens(ctx context.Context, orgID string, limit int) (int, error) {
	rows, err := r.ListAPITokenPage(ctx, orgID, "", limit)
	return len(rows), err
}
func (r *fakeRepo) CountLiveAPITokens(ctx context.Context, orgID string, now time.Time, limit int) (int, error) {
	all, _ := r.ListAPITokensByOrg(ctx, orgID)
	n := 0
	for _, t := range all {
		if (t.ExpiresAt == nil || t.ExpiresAt.After(now)) && n < limit {
			n++
		}
	}
	return n, nil
}
func (r *fakeRepo) ListAPITokensByCreator(ctx context.Context, orgID, userID string) ([]domain.APIToken, error) {
	all, _ := r.ListAPITokensByOrg(ctx, orgID)
	var out []domain.APIToken
	for _, t := range all {
		if t.CreatedBy == userID {
			out = append(out, t)
		}
	}
	return out, nil
}
func (r *fakeRepo) DeleteExpiredAPITokens(_ context.Context, orgID string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, t := range r.apiTokens {
		if t.OrgID == orgID && t.ExpiresAt != nil && !t.ExpiresAt.After(now) {
			delete(r.apiTokens, id)
		}
	}
	return nil
}
