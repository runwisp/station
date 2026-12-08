// Package runnerauth answers req.runner.auth. The hub runs the daemon's
// authentication handshake on every WS connect, but only the api module holds
// the token keys, so the hub asks over the event bus to check the daemon's
// proof and derive the session keys.
//
// Hard rule (AGENTS.md): only the api module touches the per-org DB on the
// runner-auth path. Hub stays purely transport.
package runnerauth

import (
	"context"
	"crypto/hmac"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/auth/runnerpsk"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// Reason values the API replies with on a rejection. They mirror the
// enum advertised by the asyncapi spec so daemons + dashboards agree.
const (
	ReasonInvalidToken  = "invalid_token"
	ReasonUnknownToken  = "unknown_token"
	ReasonExpired       = "expired"
	ReasonInternalError = "internal_error"
)

// authCacheTTL bounds how long a positive auth decision is trusted without
// re-reading the org DB. Short enough that any missed revocation self-heals
// quickly; long enough to absorb a daemon reconnect storm and to keep runner
// reconnects working through a brief DB blip. Each entry's TTL is further
// capped so it never outlives the token's own expiry.
const authCacheTTL = 15 * time.Minute

// TokenRepo is the per-org-DB surface needed to verify a runner token.
type TokenRepo interface {
	GetRunnerTokenByHash(ctx context.Context, hash string) (domain.RunnerToken, error)
	TouchRunnerTokenLastUsedAt(ctx context.Context, runnerID, hash string, t time.Time) error
}

// RepoFor opens a TokenRepo bound to a single org. The returned closer must
// be invoked. Tests substitute a map-backed fake; production wraps
// *orgrepo.Repo via orgrepo.For.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (TokenRepo, func(), error)
}

// Responder is the long-lived subscriber that handles req.runner.auth.
type Responder struct {
	repo   RepoFor
	keys   *secretbox.Box
	cache  *memstate.RunnerAuthCache
	pub    core.EventPublisher
	clock  timex.Clock
	logger *slog.Logger
	// gone holds the orgs deleted while this process runs (orgID → struct{}).
	// Their tokens are refused, cached or not, from the deletion on, before
	// the purge removes them. ponytail: never pruned, one id per deleted org.
	gone sync.Map
}

// Deps groups Responder constructor arguments. Cache is optional: a nil cache
// disables memoization and every request hits the org DB (today's behavior).
type Deps struct {
	Repo RepoFor
	// TokenKeys opens the stored token keys (config.RunnerKeyBox).
	TokenKeys *secretbox.Box
	Cache     *memstate.RunnerAuthCache
	// Publisher (optional) announces each WS upgrade's token (token_used),
	// which arms its expiry warning in the scheduler.
	Publisher core.EventPublisher
	Clock     timex.Clock
	Logger    *slog.Logger
}

// New builds a Responder.
func New(d Deps) *Responder {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Responder{repo: d.Repo, keys: d.TokenKeys, cache: d.Cache, pub: d.Publisher, clock: d.Clock, logger: logger}
}

// Subscribe registers the responder on req.runner.auth and answers every
// request until ctx is cancelled.
func (r *Responder) Subscribe(ctx context.Context, bus core.Replier, queue string) error {
	return bus.SubscribeReply(ctx, msg.TopicReqRunnerAuth, queue, func(m core.InboundMessage) ([]byte, error) {
		return r.handle(ctx, m)
	})
}

// SubscribeOrgDeleted refuses the runner tokens of every org deleted from now
// on. Fan-out: the refusal is this process's own.
func (r *Responder) SubscribeOrgDeleted(ctx context.Context, bus core.Subscriber) error {
	return bus.Subscribe(ctx, msg.TopicFilterEventsOrgDeleted, "", func(m core.InboundMessage) {
		var ev msg.OrgDeletedEvent
		if err := wire.Decode(m.Data, &ev); err != nil || ev.OrgID == "" {
			r.logger.Warn("runnerauth: bad org deleted event", "err", err)
			return
		}
		r.gone.Store(ev.OrgID, struct{}{})
	})
}

func (r *Responder) handle(ctx context.Context, m core.InboundMessage) ([]byte, error) {
	var req msg.RunnerAuthRequest
	if err := wire.Decode(m.Data, &req); err != nil {
		r.logger.Warn("runnerauth: malformed request", "err", err)
		return r.encodeReject(ReasonInvalidToken)
	}
	reply := r.authorize(ctx, req)
	if reply.Authorized && r.pub != nil {
		ev := msg.RunnerTokenUsedEvent{OrgID: reply.OrgID, RunnerID: reply.RunnerID, TokenHash: req.TokenHash, ExpiresAt: reply.ExpiresAt}
		if err := r.pub.Publish(ctx, msg.TopicRunnerTokenUsed(reply.OrgID, reply.RunnerID), ev); err != nil {
			r.logger.Warn("runnerauth: publish token used", "orgId", reply.OrgID, "err", err)
		}
	}
	return r.encode(reply)
}

func (r *Responder) authorize(ctx context.Context, req msg.RunnerAuthRequest) msg.RunnerAuthReply {
	if req.OrgID == "" || len(req.TokenHash) != 64 {
		return msg.RunnerAuthReply{Authorized: false, Reason: ReasonInvalidToken}
	}
	hash := req.TokenHash
	now := r.clock.Now().UTC()
	if _, gone := r.gone.Load(req.OrgID); gone {
		// Drop only the gone org's own entry: the request names the org, so
		// an unchecked delete would let anyone evict any token's entry.
		if e, ok := r.cacheGet(ctx, hash); ok && e.OrgID == req.OrgID {
			r.cacheDel(ctx, hash)
		}
		return msg.RunnerAuthReply{Authorized: false, Reason: ReasonUnknownToken}
	}
	var keys runnerpsk.Keys
	entry, reason := r.tokenEntry(ctx, req.OrgID, hash, now, func(e memstate.RunnerAuthEntry) string {
		var reason string
		keys, reason = r.verify(req, e)
		return reason
	})
	if reason != "" {
		return msg.RunnerAuthReply{Authorized: false, Reason: reason}
	}
	return msg.RunnerAuthReply{
		Authorized: true,
		OrgID:      entry.OrgID,
		RunnerID:   entry.RunnerID,
		ExpiresAt:  entry.ExpiresAt,
		KeyD2S:     keys.D2S,
		KeyS2D:     keys.S2D,
	}
}

// verify checks the daemon's proof against the token key and derives the
// session keys; a non-empty reason refuses it.
func (r *Responder) verify(req msg.RunnerAuthRequest, entry memstate.RunnerAuthEntry) (runnerpsk.Keys, string) {
	key, err := r.keys.Open(entry.SealedKey)
	if err != nil {
		r.logger.Warn("runnerauth: open token key", "orgId", entry.OrgID, "err", err)
		return runnerpsk.Keys{}, ReasonInternalError
	}
	keys, err := runnerpsk.SessionKeys([]byte(key), req.Shared, req.Transcript)
	if err != nil {
		return runnerpsk.Keys{}, ReasonInternalError
	}
	if !hmac.Equal(req.Proof, runnerpsk.Proof(keys.MAC, req.Transcript)) {
		return runnerpsk.Keys{}, ReasonInvalidToken
	}
	return keys, ""
}

// tokenEntry finds the token, from the cache or the org DB, and checks it
// with verify; a non-empty reason refuses it. Only a verified token is
// touched and cached: its hash is no secret, so a stranger naming it must
// leave no trace.
func (r *Responder) tokenEntry(ctx context.Context, orgID, hash string, now time.Time, verify func(memstate.RunnerAuthEntry) string) (memstate.RunnerAuthEntry, string) {
	// Cache hit: skip the per-org-DB read entirely. This is the hot path on a
	// daemon reconnect storm and keeps reconnects working through a brief
	// DB blip. Expiry is re-checked here (the entry can outlast a token
	// that expires mid-window); an expired hit is invalidated and falls
	// through to the authoritative lookup.
	// A hit for another org falls through untouched: deleting it would let
	// anyone who names a token's hash with the wrong org evict its entry.
	if entry, ok := r.cacheGet(ctx, hash); ok && entry.OrgID == orgID {
		if entry.ExpiresAt.After(now) {
			return entry, verify(entry)
		}
		r.cacheDel(ctx, hash)
	}

	repo, closeFn, err := r.repo.Open(ctx, orgID)
	if err != nil {
		// Treat a missing/bad org DB as "unknown_token" so the daemon
		// gets a stable rejection rather than a leaked internal error,
		// but log so an operator can investigate.
		r.logger.Warn("runnerauth: open org db", "orgId", orgID, "err", err)
		if errors.Is(err, core.ErrNotFound) {
			return memstate.RunnerAuthEntry{}, ReasonUnknownToken
		}
		return memstate.RunnerAuthEntry{}, ReasonInternalError
	}
	defer closeFn()

	row, err := repo.GetRunnerTokenByHash(ctx, hash)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return memstate.RunnerAuthEntry{}, ReasonUnknownToken
		}
		r.logger.Warn("runnerauth: get token", "orgId", orgID, "err", err)
		return memstate.RunnerAuthEntry{}, ReasonInternalError
	}
	entry := memstate.RunnerAuthEntry{OrgID: orgID, RunnerID: row.RunnerID, ExpiresAt: row.ExpiresAt, SealedKey: row.SealedKey}
	if !row.ExpiresAt.After(now) {
		// Refused either way. Only a daemon proving it holds the key is
		// noted on the runner: a token's hash is no secret.
		if r.cache != nil && verify(entry) == "" {
			r.cache.NoteExpiredToken(orgID, row.RunnerID)
		}
		return memstate.RunnerAuthEntry{}, ReasonExpired
	}
	if reason := verify(entry); reason != "" {
		return memstate.RunnerAuthEntry{}, reason
	}

	// Best-effort touch: failure here doesn't deny the auth. Only runs on a
	// cache miss, so last_used_at is accurate to within the cache window.
	if err := repo.TouchRunnerTokenLastUsedAt(ctx, row.RunnerID, hash, now); err != nil {
		r.logger.Warn("runnerauth: touch last_used_at", "orgId", orgID, "err", err)
	}

	// Populate the cache. Cap the TTL so the entry never outlives the token.
	r.cacheSet(ctx, hash, entry, now)
	return entry, ""
}

// cacheGet reads the positive-auth cache. A nil cache or any error is a miss:
// the caller falls through to the DB, so the cache never denies auth.
func (r *Responder) cacheGet(ctx context.Context, hash string) (memstate.RunnerAuthEntry, bool) {
	if r.cache == nil {
		return memstate.RunnerAuthEntry{}, false
	}
	entry, ok, err := r.cache.Get(ctx, hash)
	if err != nil {
		r.logger.Warn("runnerauth: cache get", "err", err)
		return memstate.RunnerAuthEntry{}, false
	}
	return entry, ok
}

// cacheSet stores a positive decision, capping the TTL to the lesser of
// authCacheTTL and the token's remaining lifetime. Best-effort.
func (r *Responder) cacheSet(ctx context.Context, hash string, entry memstate.RunnerAuthEntry, now time.Time) {
	if r.cache == nil {
		return
	}
	ttl := authCacheTTL
	if remaining := entry.ExpiresAt.Sub(now); remaining < ttl {
		ttl = remaining
	}
	if ttl <= 0 {
		return
	}
	if err := r.cache.Set(ctx, hash, entry, ttl); err != nil {
		r.logger.Warn("runnerauth: cache set", "err", err)
	}
}

// cacheDel invalidates a cache entry. Best-effort.
func (r *Responder) cacheDel(ctx context.Context, hash string) {
	if r.cache == nil {
		return
	}
	if err := r.cache.Del(ctx, hash); err != nil {
		r.logger.Warn("runnerauth: cache del", "err", err)
	}
}

func (r *Responder) encode(reply msg.RunnerAuthReply) ([]byte, error) {
	data, err := wire.Encode(reply)
	if err != nil {
		r.logger.Error("runnerauth: encode reply", "err", err)
		return nil, err
	}
	return data, nil
}

func (r *Responder) encodeReject(reason string) ([]byte, error) {
	return r.encode(msg.RunnerAuthReply{Authorized: false, Reason: reason})
}
