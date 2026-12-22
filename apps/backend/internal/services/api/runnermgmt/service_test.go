package runnermgmt

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// keyed gives svc a token-key box, without which it refuses to mint.
func keyed(svc *Service) *Service {
	b, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		panic(err)
	}
	svc.SetTokenKeys(b)
	return svc
}

func newService() (*Service, *fakeRepoFor) {
	repo := newFakeRepoFor()
	clock := timex.System()
	return keyed(New(repo, nil, nil, nil, nil, nil, clock)), repo
}

// newServiceWithCache wires a real runner-auth cache so tests can assert that
// revocation and deletion purge it.
func newServiceWithCache() (*Service, *memstate.RunnerAuthCache) {
	cache := memstate.NewRunnerAuthCache(nil)
	return keyed(New(newFakeRepoFor(), nil, nil, nil, cache, nil, timex.System())), cache
}

func TestCreateRunner(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()

	r, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "runner-a"})
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "runner-a" || !r.Enabled {
		t.Fatalf("unexpected runner: %+v", r)
	}
}

func TestUpdateRunner(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}

	disabled := false
	limit := 5
	updated, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{
		Enabled:          &disabled,
		ConcurrencyLimit: &limit,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Enabled || updated.ConcurrencyLimit == nil || *updated.ConcurrencyLimit != 5 {
		t.Fatalf("unexpected runner: %+v", updated)
	}

	// An omitted limit is kept; a cleared one is gone.
	if updated, err = svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{}); err != nil || updated.ConcurrencyLimit == nil {
		t.Fatalf("omitted limit: %+v, %v", updated, err)
	}
	if updated, err = svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{ClearConcurrencyLimit: true}); err != nil || updated.ConcurrencyLimit != nil {
		t.Fatalf("cleared limit: %+v, %v", updated, err)
	}
}

func TestUpdateRunnerNotFound(t *testing.T) {
	svc, _ := newService()
	_, err := svc.UpdateRunner(context.Background(), "org-1", "missing", UpdateRunnerInput{})
	if !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("err = %v, want ErrRunnerNotFound", err)
	}
}

func TestDeleteRunner(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteRunner(ctx, "org-1", "r"); err != nil {
		t.Fatal(err)
	}
	_, err := svc.GetRunner(ctx, "org-1", "r")
	if !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("err = %v, want ErrRunnerNotFound after delete", err)
	}
}

func TestMintAndListTokens(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}

	r, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if r.Token == "" || r.Hash == "" || r.Hint == "" {
		t.Fatalf("missing fields: %+v", r)
	}
	tokens, _, _, err := svc.ListTokens(ctx, "org-1", "r", nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0].Hash != r.Hash || tokens[0].CreatedBy != "u1" {
		t.Fatalf("tokens = %+v", tokens)
	}
}

func TestRevokeTokenNotFound(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RevokeToken(ctx, "org-1", "r", "nonexistent-hash"); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("err = %v, want ErrTokenNotFound", err)
	}
}

func TestMintTokenForMissingRunner(t *testing.T) {
	svc, _ := newService()
	_, err := svc.MintToken(context.Background(), "org-1", "missing-runner", "u1", 0, false)
	if !errors.Is(err, ErrRunnerNotFound) {
		t.Fatalf("err = %v, want ErrRunnerNotFound", err)
	}
}

func TestRevokeTokenPurgesAuthCache(t *testing.T) {
	svc, cache := newServiceWithCache()
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	minted, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = cache.Set(ctx, minted.Hash, memstate.RunnerAuthEntry{OrgID: "org-1", RunnerID: "r"}, time.Hour)
	if err := svc.RevokeToken(ctx, "org-1", "r", minted.Hash); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Get(ctx, minted.Hash); ok {
		t.Fatal("revoke should purge the token hash from the auth cache")
	}
}

func TestDeleteRunnerPurgesAuthCache(t *testing.T) {
	svc, cache := newServiceWithCache()
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	t1, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	t2, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{t1.Hash, t2.Hash} {
		_ = cache.Set(ctx, h, memstate.RunnerAuthEntry{OrgID: "org-1", RunnerID: "r"}, time.Hour)
	}
	if err := svc.DeleteRunner(ctx, "org-1", "r"); err != nil {
		t.Fatal(err)
	}
	// Both of the runner's token hashes must be purged.
	for _, h := range []string{t1.Hash, t2.Hash} {
		if _, ok, _ := cache.Get(ctx, h); ok {
			t.Fatalf("delete should purge runner token hash %s", h)
		}
	}
}

func TestListConnectionsReconcilesOrphans(t *testing.T) {
	repo := newFakeRepoFor()
	live := &fakeLive{conns: []domain.RunnerConnection{{ID: "conn-live"}}}
	svc := keyed(New(repo, nil, live, nil, nil, nil, timex.System()))
	ctx := context.Background()

	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	old := now.Add(-time.Hour)
	recent := now.Add(-time.Minute)
	stamped := now.Add(-30 * time.Minute)
	store := repo.stores["org-1"]
	store.connections["r"] = []domain.RunnerConnection{
		// Orphan: open for an hour, no live record: the station stopped with it.
		{ID: "conn-orphan", RunnerID: "r", ConnectedAt: old},
		// Genuinely live: open and present in the registry.
		{ID: "conn-live", RunnerID: "r", ConnectedAt: old},
		// Too fresh to judge: inside the grace window, left alone.
		{ID: "conn-fresh", RunnerID: "r", ConnectedAt: recent},
		// Already closed: untouched.
		{ID: "conn-done", RunnerID: "r", ConnectedAt: old, DisconnectedAt: &stamped},
	}

	conns, _, _, err := svc.ListConnections(ctx, "org-1", "r", false, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]domain.RunnerConnection{}
	for _, c := range conns {
		byID[c.ID] = c
	}
	if byID["conn-orphan"].DisconnectedAt == nil {
		t.Fatal("orphan row not stamped disconnected")
	}
	if byID["conn-live"].DisconnectedAt != nil {
		t.Fatal("live row wrongly stamped disconnected")
	}
	if byID["conn-fresh"].DisconnectedAt != nil {
		t.Fatal("fresh row wrongly stamped disconnected")
	}
	if got := byID["conn-done"].DisconnectedAt; got == nil || !got.Equal(stamped) {
		t.Fatalf("closed row stamp changed: %v", got)
	}
	// The stamp must be persisted, not just projected onto the response.
	for _, c := range store.connections["r"] {
		if c.ID == "conn-orphan" && c.DisconnectedAt == nil {
			t.Fatal("orphan stamp not persisted to the store")
		}
	}
}

func TestListConnectionsNoLiveRegistryLeavesRows(t *testing.T) {
	repo := newFakeRepoFor()
	svc := keyed(New(repo, nil, nil, nil, nil, nil, timex.System()))
	ctx := context.Background()

	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	repo.stores["org-1"].connections["r"] = []domain.RunnerConnection{
		{ID: "conn-old", RunnerID: "r", ConnectedAt: time.Now().UTC().Add(-time.Hour)},
	}
	conns, _, _, err := svc.ListConnections(ctx, "org-1", "r", false, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	if conns[0].DisconnectedAt != nil {
		t.Fatal("row stamped without a live registry to consult")
	}
}

func TestListExecutionsAndConnectionsEmpty(t *testing.T) {
	svc, _ := newService()
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	conns, _, _, err := svc.ListConnections(ctx, "org-1", "r", false, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(conns) != 0 {
		t.Fatalf("connections = %d, want 0", len(conns))
	}
	execs, _, _, err := svc.ListExecutionsByRunner(ctx, "org-1", "r", domain.ExecutionListFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(execs) != 0 {
		t.Fatalf("executions = %d, want 0", len(execs))
	}
}

// Revoking a token drops the sockets that used it; deleting the runner drops
// all of them.
func TestRevokeAndDeleteDisconnectSockets(t *testing.T) {
	pub := &pubrec.Publisher{}
	svc := keyed(New(newFakeRepoFor(), pub, nil, nil, nil, nil, timex.System()))
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	minted, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RevokeToken(ctx, "org-1", "r", minted.Hash); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteRunner(ctx, "org-1", "r"); err != nil {
		t.Fatal(err)
	}
	want := []msg.RunnerDisconnectCmd{
		{OrgID: "org-1", RunnerID: "r", TokenHash: minted.Hash, Reason: msg.DisconnectReasonTokenRevoked},
		{OrgID: "org-1", RunnerID: "r", Reason: msg.DisconnectReasonRunnerDeleted},
	}
	if cmds := pubrec.Payloads[msg.RunnerDisconnectCmd](pub); !slices.Equal(cmds, want) {
		t.Fatalf("disconnect cmds = %+v, want %+v", cmds, want)
	}
}

// A failed archive delete keeps the runner, so a retry can finish the job.
func TestDeleteRunnerKeepsRunnerWhenArchiveDeleteFails(t *testing.T) {
	svc, _ := newServiceWithCache()
	svc.SetArchives(failingArchives{})
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteRunner(ctx, "org-1", "r"); err == nil {
		t.Fatal("delete succeeded although its archives couldn't be deleted")
	}
	if _, err := svc.GetRunner(ctx, "org-1", "r"); err != nil {
		t.Fatalf("runner gone after a failed archive delete: %v", err)
	}
}
