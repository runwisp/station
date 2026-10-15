package platformrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertAPIToken stores a new org API token (hash only) and returns the row.
func (r *Repo) InsertAPIToken(ctx context.Context, t domain.APIToken) (domain.APIToken, error) {
	perms, err := encodeStringSliceJSON(t.Permissions)
	if err != nil {
		return domain.APIToken{}, fmt.Errorf("encode permissions: %w", err)
	}
	row, err := r.q.InsertAPIToken(ctx, platformsqlc.InsertAPITokenParams{
		ID:          t.ID,
		OrgID:       t.OrgID,
		Name:        t.Name,
		Hash:        t.Hash,
		Hint:        t.Hint,
		CreatedBy:   t.CreatedBy,
		Permissions: perms,
		CreatedAt:   timeToEpochMS(t.CreatedAt),
		ExpiresAt:   nullableTimeToEpochMS(t.ExpiresAt),
	})
	if err != nil {
		return domain.APIToken{}, mapNotFound(err)
	}
	return toDomainAPIToken(row)
}

// ListAPITokenPage reads one page of an org's tokens, newest first, after
// the id after ("" for the first page).
func (r *Repo) ListAPITokenPage(ctx context.Context, orgID, after string, limit int) ([]domain.APIToken, error) {
	rows, err := r.q.ListAPITokenPage(ctx, platformsqlc.ListAPITokenPageParams{OrgID: orgID, After: after, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainAPIToken)
}

// CountAPITokens counts an org's tokens, up to limit.
func (r *Repo) CountAPITokens(ctx context.Context, orgID string, limit int) (int, error) {
	n, err := r.q.CountAPITokens(ctx, platformsqlc.CountAPITokensParams{OrgID: orgID, Limit: int64(limit)})
	return int(n), err
}

// CountLiveAPITokens counts an org's tokens not expired at now, up to limit.
func (r *Repo) CountLiveAPITokens(ctx context.Context, orgID string, now time.Time, limit int) (int, error) {
	n, err := r.q.CountLiveAPITokens(ctx, platformsqlc.CountLiveAPITokensParams{OrgID: orgID, Now: timeToEpochMS(now), Limit: int64(limit)})
	return int(n), err
}

// DeleteExpiredAPITokens drops an org's tokens expired at now.
func (r *Repo) DeleteExpiredAPITokens(ctx context.Context, orgID string, now time.Time) error {
	return r.q.DeleteExpiredAPITokens(ctx, platformsqlc.DeleteExpiredAPITokensParams{OrgID: orgID, Now: timeToEpochMS(now)})
}

// ListAPITokensByCreator returns the org's tokens userID created.
func (r *Repo) ListAPITokensByCreator(ctx context.Context, orgID, userID string) ([]domain.APIToken, error) {
	rows, err := r.q.ListAPITokensByCreator(ctx, platformsqlc.ListAPITokensByCreatorParams{OrgID: orgID, CreatedBy: userID})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainAPIToken)
}

// GetAPITokenByHash looks a token up by the SHA-256 hex of its plaintext.
func (r *Repo) GetAPITokenByHash(ctx context.Context, hash string) (domain.APIToken, error) {
	row, err := r.q.GetAPITokenByHash(ctx, hash)
	if err != nil {
		return domain.APIToken{}, mapNotFound(err)
	}
	return toDomainAPIToken(row)
}

