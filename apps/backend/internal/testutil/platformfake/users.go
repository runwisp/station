package platformfake

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

func (r *Repo) InsertUser(ctx context.Context, u domain.User) (domain.User, error) {
	if _, err := r.GetUserByEmail(ctx, u.Email); err == nil {
		return domain.User{}, errors.New("duplicate email")
	}
	return insert(r, r.Users, u.ID, u)
}

func (r *Repo) InsertUserGated(ctx context.Context, u domain.User, gate func(int64) error) (domain.User, error) {
	n, _ := r.CountUsers(ctx)
	if err := gate(n); err != nil {
		return domain.User{}, err
	}
	created, err := r.InsertUser(ctx, u)
	if err == nil && n == 0 {
		r.Operator = created.ID
	}
	return created, err
}

func (r *Repo) InstallationOperator(context.Context) (string, error) { return r.Operator, nil }

func (r *Repo) CountUsers(context.Context) (int64, error) {
	r.Lock()
	defer r.Unlock()
	return int64(len(r.Users)), nil
}

func (r *Repo) GetUserByID(_ context.Context, id string) (domain.User, error) {
	return get(r, r.Users, id)
}

func (r *Repo) GetUserByEmail(_ context.Context, email string) (domain.User, error) {
	return first(r, r.Users, func(u domain.User) bool { return u.Email == email })
}

func (r *Repo) SetUserLastActiveOrg(_ context.Context, userID, orgID string) error {
	_ = update(r, r.Users, userID, func(u *domain.User) { u.LastActiveOrgID = orgID })
	return nil
}

func (r *Repo) UpdateUserPasswordHash(_ context.Context, userID, hash string, now time.Time) error {
	return update(r, r.Users, userID, func(u *domain.User) {
		u.PasswordHash, u.UpdatedAt, u.PendingEmail, u.PendingEmailExpiresAt = &hash, now, "", nil
	})
}

func (r *Repo) UpdateUserEmailVerified(_ context.Context, userID, _ string, at time.Time) error {
	return update(r, r.Users, userID, func(u *domain.User) { u.EmailVerifiedAt = &at })
}

func (r *Repo) UpdateUserProfile(_ context.Context, u domain.User) error {
	_, err := replace(r, r.Users, u.ID, u)
	return err
}

func (r *Repo) SetUserPendingEmail(_ context.Context, u domain.User) error {
	return update(r, r.Users, u.ID, func(row *domain.User) {
		row.PendingEmail, row.PendingEmailExpiresAt = u.PendingEmail, u.PendingEmailExpiresAt
	})
}

func (r *Repo) ApplyUserPendingEmail(ctx context.Context, userID, email string, image *string, at time.Time) error {
	if _, err := r.GetUserByEmail(ctx, email); err == nil {
		return core.ErrConflict
	}
	if u, err := r.GetUserByID(ctx, userID); err != nil || u.PendingEmail != email {
		return core.ErrNotFound
	}
	return update(r, r.Users, userID, func(u *domain.User) {
		u.Email, u.EmailVerifiedAt, u.Image, u.PendingEmail, u.PendingEmailExpiresAt = email, &at, image, "", nil
	})
}

func (r *Repo) DeleteUser(_ context.Context, id string) error {
	return remove(r, r.Users, func(u domain.User) bool { return u.ID == id })
}

func (r *Repo) UserOIDCStanding(_ context.Context, userID string) (bool, *time.Time, error) {
	r.Lock()
	defer r.Unlock()
	at, linked := r.OIDCCheckedAt[userID]
	return linked, at, nil
}

// ---------- two-factor sign-in ----------

// TwoFactor is a user_two_factor row.
type TwoFactor struct {
	domain.TwoFactor
	RecoveryCodes []string // hashes
}

func (r *Repo) GetTwoFactor(_ context.Context, userID string) (domain.TwoFactor, error) {
	row, err := get(r, r.TwoFactor, userID)
	row.RecoveryCodesLeft = len(row.RecoveryCodes)
	return row.TwoFactor, err
}

func (r *Repo) InsertTwoFactor(_ context.Context, userID string, tf domain.TwoFactor, codeHashes []string, _ time.Time) (bool, error) {
	if _, err := get(r, r.TwoFactor, userID); err == nil {
		return false, nil
	}
	_, err := insert(r, r.TwoFactor, userID, TwoFactor{TwoFactor: tf, RecoveryCodes: codeHashes})
	return true, err
}

func (r *Repo) UseTwoFactorStep(_ context.Context, userID string, step int64) (used bool, _ error) {
	_ = update(r, r.TwoFactor, userID, func(t *TwoFactor) {
		if used = t.LastStep < step; used {
			t.LastStep = step
		}
	})
	return used, nil
}

func (r *Repo) UseRecoveryCode(_ context.Context, userID, codeHash string) (used bool, _ error) {
	_ = update(r, r.TwoFactor, userID, func(t *TwoFactor) {
		if i := slices.Index(t.RecoveryCodes, codeHash); i >= 0 {
			t.RecoveryCodes, used = slices.Delete(slices.Clone(t.RecoveryCodes), i, i+1), true
		}
	})
	return used, nil
}

func (r *Repo) ReplaceRecoveryCodes(_ context.Context, userID string, codeHashes []string) (bool, error) {
	return update(r, r.TwoFactor, userID, func(t *TwoFactor) { t.RecoveryCodes = codeHashes }) == nil, nil
}

func (r *Repo) DeleteTwoFactor(_ context.Context, userID string) (bool, error) {
	r.Lock()
	defer r.Unlock()
	_, on := r.TwoFactor[userID]
	delete(r.TwoFactor, userID)
	return on, nil
}

// ---------- API tokens ----------

func (r *Repo) InsertAPIToken(_ context.Context, t domain.APIToken) (domain.APIToken, error) {
	return insert(r, r.APITokens, t.ID, t)
}

func (r *Repo) GetAPIToken(_ context.Context, orgID, id string) (domain.APIToken, error) {
	return first(r, r.APITokens, func(t domain.APIToken) bool { return t.ID == id && t.OrgID == orgID })
}

func (r *Repo) GetAPITokenByHash(_ context.Context, hash string) (domain.APIToken, error) {
	return first(r, r.APITokens, func(t domain.APIToken) bool { return t.Hash == hash })
}

func (r *Repo) ListAPITokensByCreator(_ context.Context, orgID, userID string) ([]domain.APIToken, error) {
	return list(r, r.APITokens, func(t domain.APIToken) bool { return t.OrgID == orgID && t.CreatedBy == userID }), nil
}

// ListAPITokenPage lists newest first.
func (r *Repo) ListAPITokenPage(_ context.Context, orgID, after string, limit int) ([]domain.APIToken, error) {
	rows := list(r, r.APITokens, func(t domain.APIToken) bool { return t.OrgID == orgID && (after == "" || t.ID < after) })
	slices.SortFunc(rows, func(a, b domain.APIToken) int { return strings.Compare(b.ID, a.ID) })
	return page(rows, limit), nil
}

func (r *Repo) CountAPITokens(ctx context.Context, orgID string, limit int) (int, error) {
	rows, err := r.ListAPITokenPage(ctx, orgID, "", limit)
	return len(rows), err
}

func (r *Repo) CountLiveAPITokens(_ context.Context, orgID string, now time.Time, limit int) (int, error) {
	live := list(r, r.APITokens, func(t domain.APIToken) bool { return t.OrgID == orgID && !expired(t, now) })
	return min(len(live), limit), nil
}

func (r *Repo) TouchAPITokenLastUsed(_ context.Context, id string, at time.Time) error {
	return update(r, r.APITokens, id, func(t *domain.APIToken) { t.LastUsedAt = &at })
}

func (r *Repo) DeleteAPIToken(ctx context.Context, orgID, id string) error {
	if _, err := r.GetAPIToken(ctx, orgID, id); err != nil {
		return core.ErrNotFound
	}
	return remove(r, r.APITokens, func(t domain.APIToken) bool { return t.ID == id })
}

func (r *Repo) DeleteAPITokensByCreator(_ context.Context, orgID, userID string) error {
	return remove(r, r.APITokens, func(t domain.APIToken) bool { return t.OrgID == orgID && t.CreatedBy == userID })
}

func (r *Repo) DeleteAPITokensByCreatorAll(_ context.Context, userID string) error {
	return remove(r, r.APITokens, func(t domain.APIToken) bool { return t.CreatedBy == userID })
}

func (r *Repo) DeleteAPITokensByOrg(_ context.Context, orgID string) error {
	return remove(r, r.APITokens, func(t domain.APIToken) bool { return t.OrgID == orgID })
}

func (r *Repo) DeleteExpiredAPITokens(_ context.Context, orgID string, now time.Time) error {
	return remove(r, r.APITokens, func(t domain.APIToken) bool { return t.OrgID == orgID && expired(t, now) })
}

func expired(t domain.APIToken, now time.Time) bool {
	return t.ExpiresAt != nil && !t.ExpiresAt.After(now)
}
