package orgrepo

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// A restart is missed by the daemon that was away for it: not by one that was
// connected, nor by a daemon connecting for the first time.
func TestMissedServiceRestarts(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "svc", "r1")
	at := func(s int64) time.Time { return time.UnixMilli(s * 1000) }
	conn := func(id, install string, from, to int64) {
		t.Helper()
		if err := r.InsertRunnerConnection(ctx, domain.RunnerConnection{ID: id, RunnerID: "r1", Fingerprint: &install, ConnectedAt: at(from)}, nil); err != nil {
			t.Fatal(err)
		}
		if to > 0 {
			if err := r.MarkRunnerConnectionDisconnected(ctx, id, at(to), "x"); err != nil {
				t.Fatal(err)
			}
		}
	}
	conn("a1", "a", 10, 20)
	conn("a2", "a", 40, 50)
	conn("a3", "a", 55, 0)
	conn("b1", "b", 5, 0)   // connected throughout
	conn("new", "c", 45, 0) // first seen after the restart

	restart := at(30)
	if err := r.SetServiceDesiredState(ctx, "svc", domain.ServiceDesiredRunning, &restart); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][]string{"a2": {"svc"}, "a3": nil, "b1": nil, "new": nil} {
		if got, err := r.MissedServiceRestarts(ctx, id); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v, %v, want %v", id, got, err, want)
		}
	}
	// A stop since then takes the restart back.
	if err := r.SetServiceDesiredState(ctx, "svc", domain.ServiceDesiredStopped, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := r.MissedServiceRestarts(ctx, "a2"); err != nil || len(got) != 0 {
		t.Errorf("after a stop: %v, %v, want none", got, err)
	}
}
