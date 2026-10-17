package platformrepo

import (
	"context"
	"time"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertVerification stores a new verification token row.
func (r *Repo) InsertVerification(ctx context.Context, v domain.Verification) (domain.Verification, error) {
	row, err := r.q.InsertVerification(ctx, platformsqlc.InsertVerificationParams{
		ID:         v.ID,
		Identifier: v.Identifier,
		Value:      v.Value,
		ExpiresAt:  timeToEpochMS(v.ExpiresAt),
		CreatedAt:  timeToEpochMS(v.CreatedAt),
		UpdatedAt:  timeToEpochMS(v.UpdatedAt),
	})
	if err != nil {
		return domain.Verification{}, mapNotFound(err)
	}
	return toVerification(row), nil
}

// GetVerificationByValue looks up an unexpired verification by identifier and
// stored value (the token hash).
func (r *Repo) GetVerificationByValue(ctx context.Context, identifier, value string, now time.Time) (domain.Verification, error) {
	row, err := r.q.GetVerificationByValue(ctx, platformsqlc.GetVerificationByValueParams{
		Identifier: identifier,
		Value:      value,
		ExpiresAt:  timeToEpochMS(now),
	})
	if err != nil {
		return domain.Verification{}, mapNotFound(err)
	}
	return toVerification(row), nil
}

// DeleteVerification removes a verification row by ID (single-use enforcement).
func (r *Repo) DeleteVerification(ctx context.Context, id string) error {
	return r.q.DeleteVerification(ctx, id)
}

// DeleteVerificationsByIdentifier removes every token issued for identifier.
func (r *Repo) DeleteVerificationsByIdentifier(ctx context.Context, identifier string) error {
	return r.q.DeleteVerificationsByIdentifier(ctx, identifier)
}

// DeleteExpiredVerifications purges every expired token, whoever it was for.
func (r *Repo) DeleteExpiredVerifications(ctx context.Context, now time.Time) error {
	return r.q.DeleteExpiredVerifications(ctx, timeToEpochMS(now))
}

// GetVerificationByValueHash looks up an unexpired verification by its stored
// token hash alone (invite accept, where only the token is supplied).
func (r *Repo) GetVerificationByValueHash(ctx context.Context, valueHash string, now time.Time) (domain.Verification, error) {
	row, err := r.q.GetVerificationByValueHash(ctx, platformsqlc.GetVerificationByValueHashParams{
		Value:     valueHash,
		ExpiresAt: timeToEpochMS(now),
	})
	if err != nil {
		return domain.Verification{}, mapNotFound(err)
	}
	return toVerification(row), nil
}

// GetLiveVerificationByIdentifier returns the newest unexpired row for
// identifier, core.ErrNotFound when there is none.
func (r *Repo) GetLiveVerificationByIdentifier(ctx context.Context, identifier string, now time.Time) (domain.Verification, error) {
	row, err := r.q.GetLiveVerificationByIdentifier(ctx, platformsqlc.GetLiveVerificationByIdentifierParams{
		Identifier: identifier,
		ExpiresAt:  timeToEpochMS(now),
	})
	if err != nil {
		return domain.Verification{}, mapNotFound(err)
	}
	return toVerification(row), nil
}

func toVerification(row platformsqlc.Verification) domain.Verification {
	return domain.Verification{
		ID:         row.ID,
		Identifier: row.Identifier,
		Value:      row.Value,
		ExpiresAt:  epochMSToTime(row.ExpiresAt),
		CreatedAt:  epochMSToTime(row.CreatedAt),
		UpdatedAt:  epochMSToTime(row.UpdatedAt),
	}
}
