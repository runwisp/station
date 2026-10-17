package platformrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// Names are display names: two orgs may share one (migration 003).
func TestOrganizationNamesNeedNotBeUnique(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	for _, id := range []string{"ops", "ops-1a2b"} {
		if _, err := r.InsertOrganization(context.Background(), domain.Organization{
			ID: id, Name: "Ops", Status: domain.OrgActive, UpdatedAt: time.Now(),
		}); err != nil {
			t.Fatalf("insert %s: %v", id, err)
		}
	}
}
