package runnermgmt

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// An org holds at most maxOrgRunners runners, and a runner at most
// maxRunnerTokens unexpired tokens.
func TestRunnerAndTokenCounts(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()
	for i := range maxOrgRunners {
		if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: fmt.Sprint("r", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "one-more"}); !errors.Is(err, ErrRunnerLimit) {
		t.Fatalf("runner past the cap: err = %v, want ErrRunnerLimit", err)
	}
	for range maxRunnerTokens {
		if _, err := svc.MintToken(ctx, "org-1", "r0", "u1", 0, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.MintToken(ctx, "org-1", "r0", "u1", 0, false); !errors.Is(err, ErrTokenLimit) {
		t.Fatalf("token past the cap: err = %v, want ErrTokenLimit", err)
	}
	if _, err := svc.MintToken(ctx, "org-1", "r1", "u1", 0, false); err != nil {
		t.Fatalf("another runner's token: %v", err)
	}
}

// Rotating with revokeOthers works at the token cap and leaves only the new
// token; the token list pages newest first.
func TestMintRevokeOthersAndTokenPages(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	for range maxRunnerTokens {
		if _, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, false); err != nil {
			t.Fatal(err)
		}
	}
	first, more, total, err := svc.ListTokens(ctx, "org-1", "r", nil, 60)
	if err != nil || len(first) != 60 || !more || total == nil || *total != maxRunnerTokens {
		t.Fatalf("first page: %d rows, more %v, total %v, err %v", len(first), more, total, err)
	}
	last := first[len(first)-1]
	rest, more, total, err := svc.ListTokens(ctx, "org-1", "r", &domain.RunnerPageKey{At: last.CreatedAt, ID: last.Hash}, 60)
	if err != nil || len(rest) != maxRunnerTokens-60 || more || total != nil {
		t.Fatalf("second page: %d rows, more %v, total %v, err %v", len(rest), more, total, err)
	}

	minted, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, true)
	if err != nil {
		t.Fatalf("rotate at the cap: %v", err)
	}
	left, _, _, err := svc.ListTokens(ctx, "org-1", "r", nil, 200)
	if err != nil || len(left) != 1 || left[0].Hash != minted.Hash {
		t.Fatalf("after rotate: %+v, %v", left, err)
	}
}

// Minting drops the runner's expired tokens, so expired ones don't pile up
// next to the cap.
func TestMintDropsExpiredTokens(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MintToken(ctx, "org-1", "r", "u1", 1, false); err != nil {
		t.Fatal(err)
	}
	svc.clock = timex.NewFakeAt(time.Now().Add(48 * time.Hour))
	minted, err := svc.MintToken(ctx, "org-1", "r", "u1", 0, false)
	if err != nil {
		t.Fatal(err)
	}
	left, _, _, err := svc.ListTokens(ctx, "org-1", "r", nil, 10)
	if err != nil || len(left) != 1 || left[0].Hash != minted.Hash {
		t.Fatalf("after mint: %+v, %v", left, err)
	}
}
