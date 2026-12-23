package platformrepo

import (
	"context"
	"strings"
	"time"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// GetTwoFactor returns the user's two-factor sign-in, core.ErrNotFound while
// it is off.
func (r *Repo) GetTwoFactor(ctx context.Context, userID string) (domain.TwoFactor, error) {
	row, err := r.q.GetTwoFactor(ctx, userID)
	if err != nil {
		return domain.TwoFactor{}, mapNotFound(err)
	}
	return domain.TwoFactor{Secret: row.Secret, LastStep: row.LastStep, RecoveryCodesLeft: int(row.RecoveryCodesLeft)}, nil
}

// InsertTwoFactor turns two-factor sign-in on; false when it already was.
func (r *Repo) InsertTwoFactor(ctx context.Context, userID string, tf domain.TwoFactor, codeHashes []string, now time.Time) (bool, error) {
	n, err := r.q.InsertTwoFactor(ctx, platformsqlc.InsertTwoFactorParams{
		UserID:        userID,
		Secret:        tf.Secret,
		LastStep:      tf.LastStep,
		CreatedAt:     timeToEpochMS(now),
		RecoveryCodes: strings.Join(codeHashes, ","),
	})
	return n > 0, err
}

// UseTwoFactorStep records step as the newest used one; false when it or a
// later one was used already.
func (r *Repo) UseTwoFactorStep(ctx context.Context, userID string, step int64) (bool, error) {
	n, err := r.q.UseTwoFactorStep(ctx, platformsqlc.UseTwoFactorStepParams{LastStep: step, UserID: userID})
	return n > 0, err
}

// UseRecoveryCode deletes the recovery code with codeHash; false when the
// user has none like it.
func (r *Repo) UseRecoveryCode(ctx context.Context, userID, codeHash string) (bool, error) {
	n, err := r.q.UseRecoveryCode(ctx, platformsqlc.UseRecoveryCodeParams{UserID: userID, CodeHash: codeHash})
	return n > 0, err
}

// ReplaceRecoveryCodes drops the user's recovery codes for new ones; false
// while two-factor sign-in is off.
func (r *Repo) ReplaceRecoveryCodes(ctx context.Context, userID string, codeHashes []string) (bool, error) {
	n, err := r.q.ReplaceRecoveryCodes(ctx, platformsqlc.ReplaceRecoveryCodesParams{UserID: userID, RecoveryCodes: strings.Join(codeHashes, ",")})
	return n > 0, err
}

// DeleteTwoFactor turns two-factor sign-in off; false when it already was.
func (r *Repo) DeleteTwoFactor(ctx context.Context, userID string) (bool, error) {
	n, err := r.q.DeleteTwoFactor(ctx, userID)
	return n > 0, err
}
