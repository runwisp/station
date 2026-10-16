package platformrepo

import (
	"fmt"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// API tokens page newest first; purging expired ones keeps live ones.
func TestAPITokenPageAndPurge(t *testing.T) {
	ctx := t.Context()
	r := New(dbtest.Platform(t), nil)
	now := time.Now()
	if _, err := r.InsertOrganization(ctx, domain.Organization{ID: "a", Name: "a", Status: domain.OrgActive, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.InsertUser(ctx, domain.User{ID: "u", Name: "u", Email: "u@x.example", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	past := now.Add(-time.Hour)
	for i := range 3 {
		tok := domain.APIToken{ID: fmt.Sprint("t", i), OrgID: "a", Name: "t", Hash: fmt.Sprint("h", i), Hint: "x", CreatedBy: "u", CreatedAt: now}
		if i == 0 {
			tok.ExpiresAt = &past
		}
		if _, err := r.InsertAPIToken(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	page, err := r.ListAPITokenPage(ctx, "a", "", 2)
	if err != nil || len(page) != 2 || page[0].ID != "t2" || page[1].ID != "t1" {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	if page, _ := r.ListAPITokenPage(ctx, "a", "t1", 2); len(page) != 1 || page[0].ID != "t0" {
		t.Errorf("second page = %+v", page)
	}
	if n, _ := r.CountLiveAPITokens(ctx, "a", now, 10); n != 2 {
		t.Errorf("live = %d, want 2", n)
	}
	if err := r.DeleteExpiredAPITokens(ctx, "a", now); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.CountAPITokens(ctx, "a", 10); n != 2 {
		t.Errorf("after purge = %d, want 2", n)
	}
}
