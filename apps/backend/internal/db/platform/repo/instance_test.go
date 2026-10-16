package platformrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

	orgs, err := r.ListInstanceOrganizationPage(ctx, "", "", "", 10)
	if err != nil || len(orgs) != 1 || orgs[0].ID != "acme" || orgs[0].Members != 1 ||
		orgs[0].CreatedAt == nil || !orgs[0].CreatedAt.Equal(now) {
		t.Fatalf("orgs = %+v, %v", orgs, err)
	}
	if n, _ := r.CountInstanceOrganizations(ctx, "ACM", 10); n != 1 {
		t.Errorf("orgs matching ACM = %d, want 1", n)
	}
	if more, _ := r.ListInstanceOrganizationPage(ctx, "", "Acme", "acme", 10); len(more) != 0 {
		t.Errorf("past the last org = %+v", more)
	}
	if _, err := r.InsertUser(ctx, domain.User{ID: "u2", Name: "Second", Email: "s@example.com", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	users, err := r.ListInstanceUserPage(ctx, "", time.Time{}, "", 1)
	if err != nil || len(users) != 1 || users[0].Email != "u@example.com" || users[0].LastActiveAt != nil {
		t.Fatalf("users = %+v, %v", users, err)
	}
	if rest, _ := r.ListInstanceUserPage(ctx, "", users[0].CreatedAt, users[0].ID, 10); len(rest) != 1 || rest[0].ID != "u2" {
		t.Errorf("second user page = %+v", rest)
	}
	if n, _ := r.CountInstanceUsers(ctx, "SECOND", 10); n != 1 {
		t.Errorf("users matching SECOND = %d, want 1", n)
	}
}
