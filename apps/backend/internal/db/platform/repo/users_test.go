package platformrepo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/util"
)

// Concurrent first signups must not both see an empty user table: under the
// signup lock exactly one gate passes, however many race.
func TestInsertUserGatedSerializesFirstSignup(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	errTaken := errors.New("instance already claimed")
	firstOnly := func(n int64) error {
		if n > 0 {
			return errTaken
		}
		return nil
	}

	const racers = 8
	var wg sync.WaitGroup
	errs := make([]error, racers)
	for i := range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := time.Now().UTC()
			_, errs[i] = r.InsertUserGated(context.Background(), domain.User{
				ID: util.NewULID(), Name: "u", Email: util.NewULID() + "@x.test", CreatedAt: now, UpdatedAt: now,
			}, firstOnly)
		}()
	}
	wg.Wait()

	created := 0
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case !errors.Is(err, errTaken):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if n, _ := r.CountUsers(context.Background()); created != 1 || n != 1 {
		t.Fatalf("created %d users (count %d), want exactly 1", created, n)
	}
}

// The first gated account claims the setup; later ones never take it over.
func TestFirstGatedUserBecomesOperator(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := context.Background()
	insert := func() domain.User {
		now := time.Now().UTC()
		u, err := r.InsertUserGated(ctx, domain.User{
			ID: util.NewULID(), Name: "u", Email: util.NewULID() + "@x.test", CreatedAt: now, UpdatedAt: now,
		}, func(int64) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	first := insert()
	insert()
	if op, err := r.InstallationOperator(ctx); err != nil || op != first.ID {
		t.Fatalf("operator = %q, %v; want %q", op, err, first.ID)
	}
}

// A verify or reset proves the address it was mailed to. An email change
// that lands while the request is in flight must not inherit that proof, or
// an account could hold someone else's address as verified (and collect its
// invites or single sign-on).
func TestUpdateUserEmailVerifiedNeedsTheProvenAddress(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := context.Background()
	now := time.Now().UTC()
	u, err := r.InsertUserGated(ctx, domain.User{
		ID: util.NewULID(), Name: "u", Email: "mine@x.test", CreatedAt: now, UpdatedAt: now,
	}, func(int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	u.Email = "victim@x.test"
	if err := r.UpdateUserProfile(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateUserEmailVerified(ctx, u.ID, "mine@x.test", now); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetUserByID(ctx, u.ID); got.EmailVerifiedAt != nil {
		t.Fatal("changed address was stamped verified by the old address's proof")
	}
	if err := r.UpdateUserEmailVerified(ctx, u.ID, "victim@x.test", now); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetUserByID(ctx, u.ID); got.EmailVerifiedAt == nil {
		t.Fatal("the current address was not stamped verified")
	}
}

// A single sign-on takeover of an unverified account ends everything its
// maker could still use, and only while the row still qualifies.
func TestTakeOverUserOIDC(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := t.Context()
	now := time.Now().UTC()
	if _, err := r.InsertOrganization(ctx, domain.Organization{ID: "o", Name: "o", Status: domain.OrgActive, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	hash := "squatter-hash"
	insert := func(id, email string, verified *time.Time) {
		t.Helper()
		if _, err := r.InsertUser(ctx, domain.User{ID: id, Name: id, Email: email, PasswordHash: &hash, EmailVerifiedAt: verified, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.InsertAPIToken(ctx, domain.APIToken{ID: id, OrgID: "o", Name: "t", Hash: id, Hint: "x", CreatedBy: id, CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if err := r.q.InsertSession(ctx, platformsqlc.InsertSessionParams{ID: id, Token: id, UserID: id, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(), ExpiresAt: now.Add(time.Hour).UnixMilli()}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.InsertTwoFactor(ctx, id, domain.TwoFactor{Secret: "s"}, nil, now); err != nil {
			t.Fatal(err)
		}
	}
	intact := func(id string) bool {
		t.Helper()
		u, _ := r.GetUserByID(ctx, id)
		_, tokErr := r.GetAPITokenByHash(ctx, id)
		sess, _ := r.q.GetSession(ctx, platformsqlc.GetSessionParams{ID: id, UserID: id})
		_, tfErr := r.GetTwoFactor(ctx, id)
		return u.PasswordHash != nil && u.OIDCSubject == "" && tokErr == nil && tfErr == nil && len(sess) == 1
	}
	insert("squat", "victim@x.test", nil)
	insert("real", "real@x.test", &now)

	// The address moved off the row, or the row's address is verified: no-op.
	if ok, err := r.TakeOverUserOIDC(ctx, "squat", "other@x.test", "iss", "sub", now); ok || err != nil || !intact("squat") {
		t.Fatalf("takeover for another address = %v, %v", ok, err)
	}
	if ok, err := r.TakeOverUserOIDC(ctx, "real", "real@x.test", "iss", "sub", now); ok || err != nil || !intact("real") {
		t.Fatalf("takeover of a verified account = %v, %v", ok, err)
	}

	if ok, err := r.TakeOverUserOIDC(ctx, "squat", "victim@x.test", "iss", "sub", now); !ok || err != nil {
		t.Fatalf("takeover = %v, %v", ok, err)
	}
	u, _ := r.GetUserByID(ctx, "squat")
	if u.PasswordHash != nil || u.EmailVerifiedAt == nil || u.OIDCIssuer != "iss" || u.OIDCSubject != "sub" {
		t.Errorf("user after takeover = %+v", u)
	}
	if _, err := r.GetAPITokenByHash(ctx, "squat"); err == nil {
		t.Error("the squatter's API token survived")
	}
	if sess, _ := r.q.GetSession(ctx, platformsqlc.GetSessionParams{ID: "squat", UserID: "squat"}); len(sess) != 0 {
		t.Error("the squatter's session survived")
	}
	if _, err := r.GetTwoFactor(ctx, "squat"); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("the squatter's two-factor sign-in survived: %v", err)
	}
	if !intact("real") {
		t.Error("the takeover touched another account")
	}
}

// The role is claimed again on a station whose last account was deleted, and
// SetInstallationOperator hands it on.
func TestInstallationOperatorAfterDelete(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := context.Background()
	add := func() string {
		t.Helper()
		now := time.Now().UTC()
		u, err := r.InsertUserGated(ctx, domain.User{
			ID: util.NewULID(), Name: "u", Email: util.NewULID() + "@x.test", CreatedAt: now, UpdatedAt: now,
		}, func(int64) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	want := func(id string) {
		t.Helper()
		if op, err := r.InstallationOperator(ctx); err != nil || op != id {
			t.Fatalf("operator = %q, %v; want %q", op, err, id)
		}
	}
	if err := r.DeleteUser(ctx, add()); err != nil {
		t.Fatal(err)
	}
	want("")
	first, second := add(), add()
	want(first)
	if err := r.SetInstallationOperator(ctx, second); err != nil {
		t.Fatal(err)
	}
	want(second)
}

// A pending email applies only while it is still the pending one and free,
// and a new password drops it.
func TestUserPendingEmail(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := context.Background()
	now := time.UnixMilli(1_700_000_000_000).UTC()
	hash := "h1"
	u, err := r.InsertUser(ctx, domain.User{ID: "u1", Name: "u", Email: "old@x.test", PasswordHash: &hash, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertUser(ctx, domain.User{ID: "u2", Name: "u", Email: "taken@x.test", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	pend := func(email string) {
		t.Helper()
		u.PendingEmail, u.PendingEmailExpiresAt = email, &now
		if err := r.SetUserPendingEmail(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() domain.User {
		t.Helper()
		got, err := r.GetUserByID(ctx, "u1")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	pend("taken@x.test")
	if got := stored(); got.PendingEmail != "taken@x.test" || !got.PendingEmailExpiresAt.Equal(now) {
		t.Fatalf("stored %+v", got)
	}
	if err := r.ApplyUserPendingEmail(ctx, "u1", "taken@x.test", nil, now); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("taken: err = %v, want ErrConflict", err)
	}
	pend("new@x.test")
	if err := r.ApplyUserPendingEmail(ctx, "u1", "taken@x.test", nil, now); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("no longer pending: err = %v, want ErrNotFound", err)
	}
	if err := r.UpdateUserPasswordHash(ctx, "u1", "h2", now); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got.PendingEmail != "" || got.PendingEmailExpiresAt != nil {
		t.Fatalf("a new password kept %+v", got)
	}
	pend("new@x.test") // read before the password changed
	if got := stored(); got.PendingEmail != "" {
		t.Fatal("a change confirmed with the old password was stored")
	}
	u = stored()
	pend("new@x.test")
	if err := r.ApplyUserPendingEmail(ctx, "u1", "new@x.test", nil, now); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got.Email != "new@x.test" || got.EmailVerifiedAt == nil || got.PendingEmail != "" {
		t.Fatalf("applied %+v", got)
	}
}
