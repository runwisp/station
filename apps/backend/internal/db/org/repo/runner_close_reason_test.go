package orgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// GetRunnerByID tells why the runner's newest connection closed, and nothing
// while it is open.
func TestGetRunnerByIDLastCloseReason(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	reason := func() string {
		t.Helper()
		got, err := r.GetRunnerByID(ctx, "r1")
		if err != nil {
			t.Fatal(err)
		}
		return got.LastCloseReason
	}
	at := time.UnixMilli(1_700_000_000_000)
	for i, c := range []struct{ id, reason string }{{"c1", "ping-timeout"}, {"c2", "client-goodbye"}} {
		conn := domain.RunnerConnection{ID: c.id, RunnerID: "r1", ConnectedAt: at.Add(time.Duration(i) * time.Minute)}
		if err := r.InsertRunnerConnection(ctx, conn, nil); err != nil {
			t.Fatal(err)
		}
		if got := reason(); got != "" {
			t.Fatalf("open connection %s: reason %q, want none", c.id, got)
		}
		if err := r.MarkRunnerConnectionDisconnected(ctx, c.id, conn.ConnectedAt.Add(time.Second), c.reason); err != nil {
			t.Fatal(err)
		}
		if got := reason(); got != c.reason {
			t.Fatalf("after closing %s: reason %q, want %q", c.id, got, c.reason)
		}
	}
}
