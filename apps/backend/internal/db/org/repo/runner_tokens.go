package orgrepo

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/core"
	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertRunnerToken writes a new token-hash row.
func (r *Repo) InsertRunnerToken(ctx context.Context, t domain.RunnerToken) (domain.RunnerToken, error) {
	row, err := r.q.InsertRunnerToken(ctx, orgsqlc.InsertRunnerTokenParams{
		OrgID:      r.orgID,
		Hash:       t.Hash,
		RunnerID:   t.RunnerID,
		Hint:       t.Hint,
		CreatedAt:  timeToEpochMS(t.CreatedAt),
		LastUsedAt: nullableTimeToEpochMS(t.LastUsedAt),
		ExpiresAt:  timeToEpochMS(t.ExpiresAt),
		CreatedBy:  ptr.NilIfZero(t.CreatedBy),
		TokenKey:   ptr.NilIfZero(t.SealedKey),
	})
	if err != nil {
		return domain.RunnerToken{}, err
	}
	return toDomainRunnerToken(row), nil
}

// GetRunnerTokenByHash fetches a token row by hash (primary key).
func (r *Repo) GetRunnerTokenByHash(ctx context.Context, hash string) (domain.RunnerToken, error) {
	row, err := r.q.GetRunnerTokenByHash(ctx, orgsqlc.GetRunnerTokenByHashParams{OrgID: r.orgID, Hash: hash})
	if err != nil {
		return domain.RunnerToken{}, mapNotFound(err)
	}
	return toDomainRunnerToken(row), nil
}

// ListRunnerTokensByRunnerID returns tokens for a runner ordered by created_at desc.
func (r *Repo) ListRunnerTokensByRunnerID(ctx context.Context, runnerID string) ([]domain.RunnerToken, error) {
	rows, err := r.q.ListRunnerTokensByRunnerID(ctx, orgsqlc.ListRunnerTokensByRunnerIDParams{OrgID: r.orgID, RunnerID: runnerID})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRunnerToken), nil
}

// ListRunnerTokenExpiries maps each of runnerIDs to when its first token
// still valid at now expires.
func (r *Repo) ListRunnerTokenExpiries(ctx context.Context, runnerIDs []string, now time.Time) (map[string]time.Time, error) {
	idsJSON, err := json.Marshal(nonNil(runnerIDs))
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListRunnerTokenExpiries(ctx, orgsqlc.ListRunnerTokenExpiriesParams{
		OrgID: r.orgID, IdsJson: string(idsJSON), ExpiresAt: timeToEpochMS(now),
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]time.Time, len(rows))
	for _, row := range rows {
		out[row.RunnerID] = epochMSToTime(row.ExpiresAt)
	}
	return out, nil
}

// DeleteRunnerToken removes a token row keyed by (hash, runnerID). Returns
// core.ErrNotFound when no row matched.
func (r *Repo) DeleteRunnerToken(ctx context.Context, runnerID, hash string) error {
	rows, err := r.q.DeleteRunnerToken(ctx, orgsqlc.DeleteRunnerTokenParams{
		OrgID:    r.orgID,
		Hash:     hash,
		RunnerID: runnerID,
	})
	if err != nil {
		return err
	}
	if rows == 0 {
		return core.ErrNotFound
	}
	return nil
}

// TouchRunnerTokenLastUsedAt updates last_used_at on a token. No-op if the
// (hash, runnerID) pair does not exist: caller must verify existence
// elsewhere.
func (r *Repo) TouchRunnerTokenLastUsedAt(ctx context.Context, runnerID, hash string, t time.Time) error {
	ms := timeToEpochMS(t)
	return r.q.TouchRunnerTokenLastUsedAt(ctx, orgsqlc.TouchRunnerTokenLastUsedAtParams{
		OrgID:      r.orgID,
		LastUsedAt: &ms,
		Hash:       hash,
		RunnerID:   runnerID,
	})
}

func toDomainRunnerToken(row orgsqlc.RunnerToken) domain.RunnerToken {
	return domain.RunnerToken{
		Hash:       row.Hash,
		RunnerID:   row.RunnerID,
		Hint:       row.Hint,
		CreatedAt:  epochMSToTime(row.CreatedAt),
		LastUsedAt: nullableEpochMS(row.LastUsedAt),
		ExpiresAt:  epochMSToTime(row.ExpiresAt),
		CreatedBy:  ptr.Deref(row.CreatedBy),
		SealedKey:  ptr.Deref(row.TokenKey),
	}
}

// pageBound is the keyset bound of a newest-first page: after the key, or
// above every row on the first page.
func pageBound(after *domain.RunnerPageKey) (int64, string) {
	if after == nil {
		return math.MaxInt64, ""
	}
	return timeToEpochMS(after.At), after.ID
}

// ListRunnerTokenPage reads up to limit of the runner's tokens, newest first,
// after the key.
func (r *Repo) ListRunnerTokenPage(ctx context.Context, runnerID string, after *domain.RunnerPageKey, limit int) ([]domain.RunnerToken, error) {
	at, hash := pageBound(after)
	rows, err := r.q.ListRunnerTokenPage(ctx, orgsqlc.ListRunnerTokenPageParams{
		OrgID: r.orgID, RunnerID: runnerID, AfterCreated: at, AfterHash: hash, Limit: int64(limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRunnerToken), nil
}

// DeleteExpiredRunnerTokens drops the runner's tokens expired at now.
func (r *Repo) DeleteExpiredRunnerTokens(ctx context.Context, runnerID string, now time.Time) error {
	return r.q.DeleteExpiredRunnerTokens(ctx, orgsqlc.DeleteExpiredRunnerTokensParams{
		OrgID: r.orgID, RunnerID: runnerID, Now: timeToEpochMS(now),
	})
}

// CountRunnerTokens counts the runner's tokens unexpired at liveAt (the zero
// time: all of them), up to limit.
func (r *Repo) CountRunnerTokens(ctx context.Context, runnerID string, liveAt time.Time, limit int) (int, error) {
	var after int64
	if !liveAt.IsZero() {
		after = timeToEpochMS(liveAt)
	}
	n, err := r.q.CountRunnerTokens(ctx, orgsqlc.CountRunnerTokensParams{
		OrgID: r.orgID, RunnerID: runnerID, LiveAfter: after, Limit: int64(limit),
	})
	return int(n), err
}

// DeleteOtherRunnerTokens revokes every token of the runner but keep and
// returns the hash and expiry of each.
func (r *Repo) DeleteOtherRunnerTokens(ctx context.Context, runnerID, keep string) ([]domain.RunnerToken, error) {
	rows, err := r.q.DeleteOtherRunnerTokens(ctx, orgsqlc.DeleteOtherRunnerTokensParams{OrgID: r.orgID, RunnerID: runnerID, Keep: keep})
	if err != nil {
		return nil, err
	}
	out := make([]domain.RunnerToken, len(rows))
	for i, row := range rows {
		out[i] = domain.RunnerToken{Hash: row.Hash, RunnerID: runnerID, ExpiresAt: epochMSToTime(row.ExpiresAt)}
	}
	return out, nil
}
