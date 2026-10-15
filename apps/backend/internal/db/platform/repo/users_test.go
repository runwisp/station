package platformrepo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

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

