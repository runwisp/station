package runnerauth

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/auth/runnertoken"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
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

// testKeys is the responder's token-key box in these tests.
var testKeys = func() *secretbox.Box {
	b, err := secretbox.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		panic(err)
	}
	return b
}()

func newResponder(adapter RepoFor, clk timex.Clock) *Responder {
	return New(Deps{Repo: adapter, TokenKeys: testKeys, Clock: clk, Logger: discardLogger()})
}

func newResponderWithCache(adapter RepoFor, cache *memstate.RunnerAuthCache, clk timex.Clock) *Responder {
	return New(Deps{Repo: adapter, TokenKeys: testKeys, Cache: cache, Clock: clk, Logger: discardLogger()})
}

// minted is a token as the station stores it.
type minted struct {
	token, hash string
	row         domain.RunnerToken
}

func mint(t *testing.T, org, runner string, expires time.Time) minted {
	t.Helper()
	token, hash, key, _, err := runnertoken.Mint(org)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := testKeys.Seal(string(key))
	if err != nil {
		t.Fatal(err)
	}
	return minted{token: token, hash: hash, row: domain.RunnerToken{Hash: hash, RunnerID: runner, ExpiresAt: expires, SealedKey: sealed}}
}

// request is what the hub asks once a daemon holding token sent its proof.
func request(t *testing.T, org, token string) msg.RunnerAuthRequest {
	t.Helper()
	shared, th := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	keys, err := runnerpsk.SessionKeys(runnerpsk.TokenKey(token), shared, th)
	if err != nil {
		t.Fatal(err)
	}
	return msg.RunnerAuthRequest{OrgID: org, TokenHash: runnerpsk.TokenHash(token), Shared: shared, Transcript: th, Proof: runnerpsk.Proof(keys.MAC, th)}
}

func cachedEntry(m minted, org string, expires time.Time) memstate.RunnerAuthEntry {
	return memstate.RunnerAuthEntry{OrgID: org, RunnerID: m.row.RunnerID, ExpiresAt: expires, SealedKey: m.row.SealedKey}
}

var testNow = time.Date(2026, 4, 29, 12, 0, 0, 0, time.UTC)

func TestAuthorize_Happy(t *testing.T) {
	m := mint(t, "org-123", "rnr-456", testNow.Add(24*time.Hour))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{m.hash: m.row}}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-123": repo}}, timex.NewFakeAt(testNow))

	req := request(t, "org-123", m.token)
	got := r.authorize(context.Background(), req)
	if !got.Authorized || got.OrgID != "org-123" || got.RunnerID != "rnr-456" || !got.ExpiresAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("got %+v", got)
	}
	want, _ := runnerpsk.SessionKeys(runnerpsk.TokenKey(m.token), req.Shared, req.Transcript)
	if !bytes.Equal(got.KeyD2S, want.D2S) || !bytes.Equal(got.KeyS2D, want.S2D) {
		t.Error("session keys are not the daemon's")
	}
	if repo.touchCalls != 1 {
		t.Errorf("touchCalls=%d want 1", repo.touchCalls)
	}
}

// A proof made without the token's key is refused, and leaves no trace: the
// token hash is no secret, so naming it must not touch or cache the token.
func TestAuthorize_WrongProofRefused(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{m.hash: m.row}}
	cache := memstate.NewRunnerAuthCache(nil)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, timex.NewFakeAt(testNow))

	req := request(t, "org-1", "rwrun_guessed")
	req.TokenHash = m.hash
	got := r.authorize(context.Background(), req)
	if got.Authorized || got.Reason != ReasonInvalidToken || got.KeyD2S != nil {
		t.Fatalf("got %+v want reason=%s", got, ReasonInvalidToken)
	}
	if repo.touchCalls != 0 {
		t.Errorf("a failed proof touched the token")
	}
	if _, ok, _ := cache.Get(context.Background(), m.hash); ok {
		t.Error("a failed proof was cached")
	}
}

func TestAuthorize_CachePopulatedOnMiss(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(24*time.Hour))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{m.hash: m.row}}
	cache := memstate.NewRunnerAuthCache(nil)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, timex.NewFakeAt(testNow))

	if got := r.authorize(context.Background(), request(t, "org-1", m.token)); !got.Authorized {
		t.Fatalf("miss should authorize via DB, got %+v", got)
	}
	entry, ok, _ := cache.Get(context.Background(), m.hash)
	if !ok || entry.OrgID != "org-1" || entry.RunnerID != "rnr-1" || entry.SealedKey != m.row.SealedKey {
		t.Fatalf("cached entry = %+v, %v", entry, ok)
	}
}

func TestAuthorize_CacheHitSkipsDB(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	// Org DB deliberately omits the token; a cache hit must NOT consult it.
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{}}
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), m.hash, cachedEntry(m, "org-1", testNow.Add(time.Hour)), time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, timex.NewFakeAt(testNow))

	got := r.authorize(context.Background(), request(t, "org-1", m.token))
	if !got.Authorized || got.OrgID != "org-1" || got.RunnerID != "rnr-1" {
		t.Fatalf("cache hit should authorize, got %+v", got)
	}
	if repo.touchCalls != 0 {
		t.Errorf("cache hit must not touch the DB, got touchCalls=%d", repo.touchCalls)
	}
}

func TestAuthorize_ExpiredCacheHitFallsThrough(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{}} // DB says unknown
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), m.hash, cachedEntry(m, "org-1", testNow.Add(-time.Minute)), time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, timex.NewFakeAt(testNow))

	if got := r.authorize(context.Background(), request(t, "org-1", m.token)); got.Authorized || got.Reason != ReasonUnknownToken {
		t.Fatalf("expired cache hit should fall through to DB (unknown), got %+v", got)
	}
	if _, ok, _ := cache.Get(context.Background(), m.hash); ok {
		t.Error("expired entry should be invalidated")
	}
}

// A cached token of another org isn't trusted for this one.
func TestAuthorize_OtherOrgCacheHitFallsThrough(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), m.hash, cachedEntry(m, "org-2", testNow.Add(time.Hour)), time.Hour)
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{}}
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, timex.NewFakeAt(testNow))

	if got := r.authorize(context.Background(), request(t, "org-1", m.token)); got.Authorized || got.Reason != ReasonUnknownToken {
		t.Fatalf("got %+v want reason=%s", got, ReasonUnknownToken)
	}
}

func TestAuthorize_MalformedRequest(t *testing.T) {
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{}}, timex.NewFakeAt(testNow))
	for _, req := range []msg.RunnerAuthRequest{{}, {OrgID: "org-1", TokenHash: "abc"}} {
		if got := r.authorize(context.Background(), req); got.Authorized || got.Reason != ReasonInvalidToken {
			t.Errorf("%+v: got %+v want reason=%s", req, got, ReasonInvalidToken)
		}
	}
}

func TestAuthorize_UnknownHash(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{}}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, timex.NewFakeAt(testNow))
	if got := r.authorize(context.Background(), request(t, "org-1", m.token)); got.Authorized || got.Reason != ReasonUnknownToken {
		t.Errorf("got %+v want reason=%s", got, ReasonUnknownToken)
	}
}

func TestAuthorize_UnknownOrg(t *testing.T) {
	m := mint(t, "org-missing", "rnr-1", testNow.Add(time.Hour))
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{}}, timex.NewFakeAt(testNow))
	if got := r.authorize(context.Background(), request(t, "org-missing", m.token)); got.Authorized || got.Reason != ReasonUnknownToken {
		t.Errorf("got %+v want reason=%s", got, ReasonUnknownToken)
	}
}

func TestAuthorize_Expired(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(-time.Second))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{m.hash: m.row}}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, timex.NewFakeAt(testNow))
	if got := r.authorize(context.Background(), request(t, "org-1", m.token)); got.Authorized || got.Reason != ReasonExpired {
		t.Errorf("got %+v want reason=%s", got, ReasonExpired)
	}
	if repo.touchCalls != 0 {
		t.Errorf("touch should not run on expired tokens, got %d calls", repo.touchCalls)
	}
}

// An expired token is noted on its runner only when the daemon proved it
// holds the key: anyone may name a token's hash.
func TestAuthorize_ExpiredNotedOnlyWithProof(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(-time.Second))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{m.hash: m.row}}
	cache := memstate.NewRunnerAuthCache(nil)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, cache, timex.NewFakeAt(testNow))

	guess := request(t, "org-1", "rwrun_guessed")
	guess.TokenHash = m.hash
	if got := r.authorize(context.Background(), guess); got.Reason != ReasonExpired {
		t.Fatalf("got %+v want reason=%s", got, ReasonExpired)
	}
	if _, ok := cache.ExpiredTokenAt("org-1", "rnr-1"); ok {
		t.Fatal("a stranger naming the hash was noted")
	}
	if got := r.authorize(context.Background(), request(t, "org-1", m.token)); got.Reason != ReasonExpired {
		t.Fatalf("got %+v want reason=%s", got, ReasonExpired)
	}
	if _, ok := cache.ExpiredTokenAt("org-1", "rnr-1"); !ok {
		t.Fatal("the daemon holding the expired token was not noted")
	}
}

func TestAuthorize_TouchFailureDoesNotFailAuth(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	repo := &fakeRepo{tokens: map[string]domain.RunnerToken{m.hash: m.row}, touchErr: errors.New("write conflict")}
	r := newResponder(&fakeRepoFor{repos: map[string]*fakeRepo{"org-1": repo}}, timex.NewFakeAt(testNow))
	if got := r.authorize(context.Background(), request(t, "org-1", m.token)); !got.Authorized {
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
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), m.hash, cachedEntry(m, "org-1", testNow.Add(time.Hour)), time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{}}, cache, timex.NewFakeAt(testNow))
	sub := &handlerSub{}
	if err := r.SubscribeOrgDeleted(t.Context(), sub); err != nil {
		t.Fatal(err)
	}
	data, err := wire.Encode(msg.OrgDeletedEvent{OrgID: "org-1"})
	if err != nil {
		t.Fatal(err)
	}
	sub.handler(core.InboundMessage{Topic: msg.TopicOrgDeleted("org-1"), Data: data})

	got := r.authorize(t.Context(), request(t, "org-1", m.token))
	if got.Authorized || got.Reason != ReasonUnknownToken {
		t.Fatalf("deleted org's token: %+v, want unknown_token", got)
	}
	if _, ok, _ := cache.Get(context.Background(), m.hash); ok {
		t.Error("cached decision kept")
	}
}

// Naming a token's hash with another org, live or deleted, must not evict
// the token's cached decision: the hash is no secret.
func TestAuthorize_WrongOrgKeepsCache(t *testing.T) {
	m := mint(t, "org-1", "rnr-1", testNow.Add(time.Hour))
	cache := memstate.NewRunnerAuthCache(nil)
	_ = cache.Set(context.Background(), m.hash, cachedEntry(m, "org-1", testNow.Add(time.Hour)), time.Hour)
	r := newResponderWithCache(&fakeRepoFor{repos: map[string]*fakeRepo{}}, cache, timex.NewFakeAt(testNow))
	r.gone.Store("org-gone", struct{}{})
	for _, org := range []string{"org-2", "org-gone"} {
		if got := r.authorize(t.Context(), request(t, org, m.token)); got.Authorized {
			t.Fatalf("%s: authorized %+v", org, got)
		}
		if _, ok, _ := cache.Get(context.Background(), m.hash); !ok {
			t.Fatalf("%s: cached decision evicted", org)
		}
	}
}
