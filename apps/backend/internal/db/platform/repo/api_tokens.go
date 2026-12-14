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
// GetAPIToken reads one of orgID's tokens.
func (r *Repo) GetAPIToken(ctx context.Context, orgID, id string) (domain.APIToken, error) {
	row, err := r.q.GetAPIToken(ctx, platformsqlc.GetAPITokenParams{OrgID: orgID, ID: id})
	if err != nil {
		return domain.APIToken{}, mapNotFound(err)
	}
	return toDomainAPIToken(row)
}

func (r *Repo) GetAPITokenByHash(ctx context.Context, hash string) (domain.APIToken, error) {
	row, err := r.q.GetAPITokenByHash(ctx, hash)
	if err != nil {
		return domain.APIToken{}, mapNotFound(err)
	}
	return toDomainAPIToken(row)
}

// TouchAPITokenLastUsed stamps last_used_at.
func (r *Repo) TouchAPITokenLastUsed(ctx context.Context, id string, at time.Time) error {
	return r.q.TouchAPITokenLastUsed(ctx, platformsqlc.TouchAPITokenLastUsedParams{
		LastUsedAt: nullableTimeToEpochMS(&at),
		ID:         id,
	})
}

// DeleteAPIToken revokes a token; reports core.ErrNotFound when the id does
// not exist in orgID.
func (r *Repo) DeleteAPIToken(ctx context.Context, orgID, id string) error {
	n, err := r.q.DeleteAPIToken(ctx, platformsqlc.DeleteAPITokenParams{ID: id, OrgID: orgID})
	if err != nil {
		return err
	}
	if n == 0 {
		return core.ErrNotFound
	}
	return nil
}

// DeleteAPITokensByCreator revokes every token a user minted in an org (used
// when the user is removed from it).
func (r *Repo) DeleteAPITokensByCreator(ctx context.Context, orgID, userID string) error {
	return r.q.DeleteAPITokensByCreator(ctx, platformsqlc.DeleteAPITokensByCreatorParams{OrgID: orgID, CreatedBy: userID})
}

// DeleteAPITokensByCreatorAll revokes every token a user minted in any org
// (used when a password is set: the recovery step must also kill tokens a
// compromise may have created).
func (r *Repo) DeleteAPITokensByCreatorAll(ctx context.Context, userID string) error {
	return r.q.DeleteAPITokensByCreatorAll(ctx, userID)
}

// DeleteAPITokensByOrg revokes every token of an org (used when the org is
// deleted).
func (r *Repo) DeleteAPITokensByOrg(ctx context.Context, orgID string) error {
	return r.q.DeleteAPITokensByOrg(ctx, orgID)
}

func toDomainAPIToken(row platformsqlc.ApiToken) (domain.APIToken, error) {
	perms, err := decodeStringSliceJSON(row.Permissions)
	if err != nil {
		return domain.APIToken{}, fmt.Errorf("repo: parse api token permissions: %w", err)
	}
	return domain.APIToken{
		ID:          row.ID,
		OrgID:       row.OrgID,
		Name:        row.Name,
		Hash:        row.Hash,
		Hint:        row.Hint,
		CreatedBy:   row.CreatedBy,
		Permissions: perms,
		CreatedAt:   epochMSToTime(row.CreatedAt),
		LastUsedAt:  nullableEpochMS(row.LastUsedAt),
		ExpiresAt:   nullableEpochMS(row.ExpiresAt),
	}, nil
}

// ClearSessionPermissionsForOrg drops orgID from userID's sessions that have
// it active, permissions included, for a member removed from it or leaving.
// middleware.ForOrg reads the membership on every request, so this only keeps
// the dashboard from reopening an org the user left. In the repo (not the
// session store) so it can share the removal's transaction.
func (r *Repo) ClearSessionPermissionsForOrg(ctx context.Context, userID, orgID string) error {
	return r.q.ClearSessionActiveOrg(ctx, platformsqlc.ClearSessionActiveOrgParams{
		UserID: userID, ActiveOrgID: &orgID,
	})
}

// RefreshSessionPermissionsForOrg rewrites the permissions cached on userID's
// sessions whose active org is orgID. In the repo (not the session store) so
// it commits with the role or membership change it follows: refreshed after
// the commit, a failure would leave a demoted user's sessions holding the
// old permissions.
func (r *Repo) RefreshSessionPermissionsForOrg(ctx context.Context, userID, orgID string, perms []string) error {
	p, err := encodeStringSliceJSON(perms)
	if err != nil {
		return fmt.Errorf("platformrepo: refresh session permissions: %w", err)
	}
	return r.q.RefreshSessionPermissionsForOrg(ctx, platformsqlc.RefreshSessionPermissionsForOrgParams{
		Permissions: &p, UserID: userID, ActiveOrgID: &orgID,
	})
}
