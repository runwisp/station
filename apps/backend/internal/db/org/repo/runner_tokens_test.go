package orgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// A token keeps the user who minted it; one minted without stays empty.
func TestRunnerTokenCreatedBy(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tk := range []domain.RunnerToken{
		{Hash: "h1", RunnerID: "r1", Hint: "a", CreatedAt: now, ExpiresAt: now.Add(time.Hour), CreatedBy: "u1"},
		{Hash: "h2", RunnerID: "r1", Hint: "b", CreatedAt: now, ExpiresAt: now.Add(time.Hour)},
	} {
		if _, err := r.InsertRunnerToken(ctx, tk); err != nil {
			t.Fatal(err)
		}
	}
	for hash, want := range map[string]string{"h1": "u1", "h2": ""} {
		got, err := r.GetRunnerTokenByHash(ctx, hash)
		if err != nil || got.CreatedBy != want {
			t.Fatalf("%s: created by %q (err %v), want %q", hash, got.CreatedBy, err, want)
		}
	}
}
