package platformrepo

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

func TestInstallationIDIsStable(t *testing.T) {
	r := New(dbtest.Platform(t), nil)
	ctx := context.Background()

	first, err := r.InstallationID(ctx)
	if err != nil || first == "" {
		t.Fatalf("first InstallationID = %q, %v", first, err)
	}
	// A racing caller's insert loses to the row that is already there.
	if err := r.q.InsertInstallationID(ctx, "loser"); err != nil {
		t.Fatalf("racing insert: %v", err)
	}
	again, err := r.InstallationID(ctx)
	if err != nil || again != first {
		t.Fatalf("second InstallationID = %q, %v; want %q", again, err, first)
	}
}
