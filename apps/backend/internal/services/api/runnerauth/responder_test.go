package runnerauth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/runnertoken"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

type fakeRepo struct {
	tokens     map[string]domain.RunnerToken // hash -> row
	getErr     error
	touchErr   error
	touchCalls int
}

func (f *fakeRepo) GetRunnerTokenByHash(_ context.Context, hash string) (domain.RunnerToken, error) {
	if f.getErr != nil {
		return domain.RunnerToken{}, f.getErr
	}
	row, ok := f.tokens[hash]
	if !ok {
		return domain.RunnerToken{}, core.ErrNotFound
	}
	return row, nil
}

func (f *fakeRepo) TouchRunnerTokenLastUsedAt(_ context.Context, _ string, _ string, _ time.Time) error {
	f.touchCalls++
	return f.touchErr
}

type fakeRepoFor struct {
	repos   map[string]*fakeRepo // orgID -> repo
	openErr error
}

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (TokenRepo, func(), error) {
	if f.openErr != nil {
		return nil, func() {}, f.openErr
	}
	repo, ok := f.repos[orgID]
	if !ok {
		return nil, func() {}, core.ErrNotFound
	}
	return repo, func() {}, nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newResponder(adapter RepoFor, clk timex.Clock) *Responder {
	return New(Deps{Repo: adapter, Clock: clk, Logger: discardLogger()})
}

func newResponderWithCache(adapter RepoFor, cache *memstate.RunnerAuthCache, clk timex.Clock) *Responder {
	return New(Deps{Repo: adapter, Cache: cache, Clock: clk, Logger: discardLogger()})
}

func TestAuthorize_CachePopulatedOnMiss(t *testing.T) {
	now := time.Date(2026, 4, 29, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-1")
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{
		hash: {Hash: hash, RunnerID: "rnr-1", ExpiresAt: now.Add(24 * time.Hour)},
	}}
	cache := memstate.NewRunnerAuthCache(nil)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, clk)

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if !got.Authorized {
		t.Fatalf("miss should authorize via DB, got %+v", got)
	}
	if repo.touchCalls != 1 {
		t.Errorf("DB path expected (touchCalls=1), got %d", repo.touchCalls)
	}
	entry, ok, _ := cache.Get(context.Background(), hash)
	if !ok {
		t.Fatalf("expected cache populated for hash on miss")
	}
	if entry.OrgID != "org-1" || entry.RunnerID != "rnr-1" {
		t.Errorf("cached entry mismatch: %+v", entry)
	}
}

func TestAuthorize_CacheHitSkipsDB(t *testing.T) {
	now := time.Date(2026, 4, 29, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-1")
	// Org DB deliberately omits the token; a cache hit must NOT consult it.
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{}}
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), hash, memstate.RunnerAuthEntry{OrgID: "org-1", RunnerID: "rnr-1", ExpiresAt: now.Add(time.Hour)}, time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, clk)

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if !got.Authorized || got.OrgID != "org-1" || got.RunnerID != "rnr-1" {
		t.Fatalf("cache hit should authorize, got %+v", got)
	}
	if repo.touchCalls != 0 {
		t.Errorf("cache hit must not touch the DB, got touchCalls=%d", repo.touchCalls)
	}
}

func TestAuthorize_ExpiredCacheHitFallsThrough(t *testing.T) {
	now := time.Date(2026, 4, 29, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-1")
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{}} // DB says unknown
	cache := memstate.NewRunnerAuthCache(nil)
	// A stale positive entry whose ExpiresAt already passed.
	_ = cache.Set(context.Background(), hash, memstate.RunnerAuthEntry{OrgID: "org-1", RunnerID: "rnr-1", ExpiresAt: now.Add(-time.Minute)}, time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, clk)

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if got.Authorized || got.Reason != ReasonUnknownToken {
		t.Fatalf("expired cache hit should fall through to DB (unknown), got %+v", got)
	}
	if _, ok, _ := cache.Get(context.Background(), hash); ok {
		t.Error("expired entry should be invalidated")
	}
}

func TestAuthorize_RunnerMismatchCacheHitFallsThrough(t *testing.T) {
	now := time.Date(2026, 4, 29, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-claimed")
	// Cache carries a different runnerID than the token decodes to: must not
	// be trusted; falls through to the DB (which here rejects as mismatch).
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{
		hash: {Hash: hash, RunnerID: "rnr-actual", ExpiresAt: now.Add(time.Hour)},
	}}
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), hash, memstate.RunnerAuthEntry{OrgID: "org-1", RunnerID: "rnr-stale", ExpiresAt: now.Add(time.Hour)}, time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, clk)

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if got.Authorized || got.Reason != ReasonRunnerMismatch {
		t.Fatalf("mismatched cache identity should fall through, got %+v", got)
	}
}

func TestAuthorize_Happy(t *testing.T) {
	now := time.Date(2026, 4, 29, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)

	token, hash, _, err := runnertoken.Mint("org-123", "rnr-456")
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{
		hash: {Hash: hash, RunnerID: "rnr-456", ExpiresAt: now.Add(24 * time.Hour)},
	}}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-123": repo}}, clk)

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})

	if !got.Authorized {
		t.Fatalf("expected authorized, got %+v", got)
	}
	if got.OrgID != "org-123" || got.RunnerID != "rnr-456" {
		t.Errorf("identity: got %+v", got)
	}
	if !got.ExpiresAt.Equal(now.Add(24 * time.Hour)) {
		t.Errorf("expiresAt: got %v", got.ExpiresAt)
	}
	if repo.touchCalls != 1 {
		t.Errorf("touchCalls=%d want 1", repo.touchCalls)
	}
}

func TestAuthorize_MalformedToken(t *testing.T) {
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{}}, timex.NewFakeAt(time.Now()))
	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: "not-a-token"})
	if got.Authorized || got.Reason != ReasonInvalidToken {
		t.Errorf("got %+v want reason=%s", got, ReasonInvalidToken)
	}
}

func TestAuthorize_UnknownHash(t *testing.T) {
	now := time.Date(2026, 4, 29, 0, 0, 0, 0, time.UTC)
	token, _, _, _ := runnertoken.Mint("org-1", "rnr-1")

	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{}}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, timex.NewFakeAt(now))

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if got.Authorized || got.Reason != ReasonUnknownToken {
		t.Errorf("got %+v want reason=%s", got, ReasonUnknownToken)
	}
}

func TestAuthorize_UnknownOrg(t *testing.T) {
	now := time.Date(2026, 4, 29, 0, 0, 0, 0, time.UTC)
	token, _, _, _ := runnertoken.Mint("org-missing", "rnr-1")
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{}}, timex.NewFakeAt(now))

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if got.Authorized || got.Reason != ReasonUnknownToken {
		t.Errorf("got %+v want reason=%s", got, ReasonUnknownToken)
	}
}

func TestAuthorize_Expired(t *testing.T) {
	now := time.Date(2026, 4, 29, 0, 0, 0, 0, time.UTC)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-1")
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{
		hash: {Hash: hash, RunnerID: "rnr-1", ExpiresAt: now.Add(-1 * time.Second)},
	}}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, timex.NewFakeAt(now))

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if got.Authorized || got.Reason != ReasonExpired {
		t.Errorf("got %+v want reason=%s", got, ReasonExpired)
	}
	if repo.touchCalls != 0 {
		t.Errorf("touch should not run on expired tokens, got %d calls", repo.touchCalls)
	}
}

func TestAuthorize_RunnerMismatch(t *testing.T) {
	now := time.Date(2026, 4, 29, 0, 0, 0, 0, time.UTC)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-claimed")
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{
		hash: {Hash: hash, RunnerID: "rnr-actual", ExpiresAt: now.Add(time.Hour)},
	}}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, timex.NewFakeAt(now))

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if got.Authorized || got.Reason != ReasonRunnerMismatch {
		t.Errorf("got %+v want reason=%s", got, ReasonRunnerMismatch)
	}
}

func TestAuthorize_TouchFailureDoesNotFailAuth(t *testing.T) {
	now := time.Date(2026, 4, 29, 0, 0, 0, 0, time.UTC)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-1")
	repo := &fakeRepo{
		tokens:   map[string]domain.RunnerToken{hash: {Hash: hash, RunnerID: "rnr-1", ExpiresAt: now.Add(time.Hour)}},
		touchErr: errors.New("write conflict"),
	}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, timex.NewFakeAt(now))

	got := r.authorize(context.Background(), msg.RunnerAuthRequest{Token: token})
	if !got.Authorized {
		t.Errorf("touch error must not fail auth; got %+v", got)
	}
}

type handlerSub struct{ handler core.MessageHandler }

func (s *handlerSub) Subscribe(_ context.Context, _, _ string, h core.MessageHandler) error {
	s.handler = h
	return nil
}

// Once its org is deleted a runner token is refused, even one whose positive
// decision is cached, and the cached decision is dropped.
func TestAuthorize_DeletedOrgRefused(t *testing.T) {
	now := time.Date(2026, 4, 29, 12, 0, 0, 0, time.UTC)
	token, hash, _, _ := runnertoken.Mint("org-1", "rnr-1")
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), hash, memstate.RunnerAuthEntry{OrgID: "org-1", RunnerID: "rnr-1", ExpiresAt: now.Add(time.Hour)}, time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{}}, cache, timex.NewFakeAt(now))
	sub := &handlerSub{}
	if err := r.SubscribeOrgDeleted(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	data, err := wire.Encode(msg.OrgDeletedEvent{OrgID: "org-1"})
	if err != nil {
		t.Fatal(err)
	}
	sub.handler(core.InboundMessage{Topic: msg.TopicOrgDeleted("org-1"), Data: data})

	got := r.authorize(t.Context(), msg.RunnerAuthRequest{Token: token})
	if got.Authorized || got.Reason != ReasonUnknownToken {
		t.Fatalf("deleted org's token: %+v, want unknown_token", got)
	}
	if _, ok, _ := cache.Get(context.Background(), hash); ok {
		t.Error("cached decision kept")
	}
}
