package platformrepo

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/ptr"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertUser writes a new user row.
func (r *Repo) InsertUser(ctx context.Context, user domain.User) (domain.User, error) {
	row, err := r.q.InsertUser(ctx, platformsqlc.InsertUserParams{
		ID:              user.ID,
		Name:            user.Name,
		Email:           user.Email,
		Image:           user.Image,
		PasswordHash:    user.PasswordHash,
		EmailVerifiedAt: nullableTimeToEpochMS(user.EmailVerifiedAt),
		CreatedAt:       timeToEpochMS(user.CreatedAt),
		UpdatedAt:       timeToEpochMS(user.UpdatedAt),
		OidcIssuer:      ptr.NilIfZero(user.OIDCIssuer),
		OidcSubject:     ptr.NilIfZero(user.OIDCSubject),
	})
	if err != nil {
		return domain.User{}, mapNotFound(err)
	}
	return toDomainUser(row), nil
}

// GetUserByOIDC fetches the user linked to subject at issuer.
func (r *Repo) GetUserByOIDC(ctx context.Context, issuer, subject string) (domain.User, error) {
	row, err := r.q.GetUserByOIDC(ctx, platformsqlc.GetUserByOIDCParams{OidcIssuer: &issuer, OidcSubject: &subject})
	if err != nil {
		return domain.User{}, mapNotFound(err)
	}
	return toDomainUser(row), nil
}

// LinkUserOIDC records issuer and subject on the user and stamps an
// unverified email verified at now.
func (r *Repo) LinkUserOIDC(ctx context.Context, userID, issuer, subject string, now time.Time) error {
	return r.q.LinkUserOIDC(ctx, platformsqlc.LinkUserOIDCParams{
		OidcIssuer:  &issuer,
		OidcSubject: &subject,
		ID:          userID,
		VerifiedAt:  timeToEpochMS(now),
	})
}

// TakeOverUserOIDC hands an account whose address was never verified to the
// single sign-on identity issuer/subject, which proved it owns email. As a
// password reset does, it ends the account's sessions and every API token it
// created, then drops the password and two-factor sign-in (whoever made the
// account holds its phone), stamps the address verified and links
// the identity, all in one transaction. Memberships stay with the account.
// It reports false, changing nothing, unless the row still holds email
// unverified and is not linked at issuer: a takeover must not follow an
// address that moved off the row while the sign-in was in flight.
func (r *Repo) TakeOverUserOIDC(ctx context.Context, userID, email, issuer, subject string, now time.Time) (bool, error) {
	var taken bool
	err := r.RunInTx(ctx, func(tx *Repo) error {
		taken = false // the closure may run again after a conflict
		u, err := tx.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if u.Email != email || u.EmailVerifiedAt != nil || (u.OIDCIssuer == issuer && u.OIDCSubject != "") {
			return nil
		}
		if err := tx.DeleteAPITokensByCreatorAll(ctx, userID); err != nil {
			return err
		}
		if err := tx.q.DeleteSessionsForUser(ctx, userID); err != nil {
			return err
		}
		if err := tx.q.UpdateUserPasswordHash(ctx, platformsqlc.UpdateUserPasswordHashParams{
			PasswordHash: nil, UpdatedAt: timeToEpochMS(now), ID: userID,
		}); err != nil {
			return err
		}
		if _, err := tx.DeleteTwoFactor(ctx, userID); err != nil {
			return err
		}
		// Stamps the address verified too (the row holds email, checked above).
		if err := tx.LinkUserOIDC(ctx, userID, issuer, subject, now); err != nil {
			return err
		}
		taken = true
		return nil
	})
	return taken, err
}

// SetUserOIDCCheckedAt records when the single sign-on provider last vouched
// for the user; nil records that it refused to.
func (r *Repo) SetUserOIDCCheckedAt(ctx context.Context, userID string, at *time.Time) error {
	return r.q.SetUserOIDCCheckedAt(ctx, platformsqlc.SetUserOIDCCheckedAtParams{
		CheckedAt: nullableTimeToEpochMS(at),
		ID:        userID,
	})
}

// UserOIDCStanding reports whether the user is linked to a single sign-on
// identity and when the provider last vouched for them (nil: never, or it
// refused to).
func (r *Repo) UserOIDCStanding(ctx context.Context, userID string) (bool, *time.Time, error) {
	row, err := r.q.GetUserOIDCStanding(ctx, userID)
	if err != nil {
		return false, nil, mapNotFound(err)
	}
	return row.OidcSubject != nil && *row.OidcSubject != "", nullableEpochMS(row.OidcCheckedAt), nil
}

// InsertUserGated inserts user in one transaction that first takes the signup
// advisory lock and recounts the users, then lets gate (given that count)
// refuse the insert. Concurrent signups gated on the count (the first-account
// bootstrap) therefore run one after the other, each seeing every earlier
// one's row. gate may run more than once (RunInTx retries) and must be pure.
func (r *Repo) InsertUserGated(ctx context.Context, user domain.User, gate func(users int64) error) (domain.User, error) {
	var created domain.User
	err := r.RunInTx(ctx, func(tx *Repo) error {
		if err := tx.q.LockUserSignup(ctx); err != nil {
			return err
		}
		n, err := tx.q.CountUsers(ctx)
		if err != nil {
			return err
		}
		if err := gate(n); err != nil {
			return err
		}
		created, err = tx.InsertUser(ctx, user)
		if err != nil || n > 0 {
			return err
		}
		// The first account claims the setup and becomes the instance operator.
		return tx.q.ClaimInstallationOperator(ctx, platformsqlc.ClaimInstallationOperatorParams{
			ID: rand.Text(), OperatorUserID: &created.ID,
		})
	})
	return created, err
}

// GetUserByID fetches a user by primary key.
func (r *Repo) GetUserByID(ctx context.Context, id string) (domain.User, error) {
	row, err := r.q.GetUserByID(ctx, id)
	if err != nil {
		return domain.User{}, mapNotFound(err)
	}
	return toDomainUser(row), nil
}

// GetUserByEmail fetches a user by email (unique).
func (r *Repo) GetUserByEmail(ctx context.Context, email string) (domain.User, error) {
	row, err := r.q.GetUserByEmail(ctx, email)
	if err != nil {
		return domain.User{}, mapNotFound(err)
	}
	return toDomainUser(row), nil
}

// UpdateUserPasswordHash updates the bcrypt hash for a user.
func (r *Repo) UpdateUserPasswordHash(ctx context.Context, userID, hash string, now time.Time) error {
	return r.q.UpdateUserPasswordHash(ctx, platformsqlc.UpdateUserPasswordHashParams{
		PasswordHash: &hash,
		UpdatedAt:    timeToEpochMS(now),
		ID:           userID,
	})
}

// UpdateUserProfile rewrites the user-editable profile fields.
func (r *Repo) UpdateUserProfile(ctx context.Context, user domain.User) error {
	return r.q.UpdateUserProfile(ctx, platformsqlc.UpdateUserProfileParams{
		Name:            user.Name,
		Email:           user.Email,
		Image:           user.Image,
		EmailVerifiedAt: nullableTimeToEpochMS(user.EmailVerifiedAt),
		UpdatedAt:       timeToEpochMS(user.UpdatedAt),
		ID:              user.ID,
	})
}

// SetUserPendingEmail records the address user moves to once it is verified
// (user.PendingEmail, "" cancels). Nothing changes if the password is no
// longer the one on user.
func (r *Repo) SetUserPendingEmail(ctx context.Context, user domain.User) error {
	return r.q.SetUserPendingEmail(ctx, platformsqlc.SetUserPendingEmailParams{
		PendingEmail: ptr.NilIfZero(user.PendingEmail),
		ExpiresAt:    nullableTimeToEpochMS(user.PendingEmailExpiresAt),
		ID:           user.ID,
		PasswordHash: user.PasswordHash,
	})
}

// ApplyUserPendingEmail moves the user to email, verified, with image as the
// avatar. core.ErrNotFound when email isn't what is pending, core.ErrConflict
// when another account has it.
func (r *Repo) ApplyUserPendingEmail(ctx context.Context, userID, email string, image *string, now time.Time) error {
	n, err := r.q.ApplyUserPendingEmail(ctx, platformsqlc.ApplyUserPendingEmailParams{
		ID: userID, Email: email, Image: image, Now: timeToEpochMS(now),
	})
	if err != nil {
		return mapConflict(err)
	}
	if n == 0 {
		return core.ErrNotFound
	}
	return nil
}

// CountUsers returns the total number of user rows. Used by the auth
// service to gate the first-user bootstrap path in invite-only signup mode.
func (r *Repo) CountUsers(ctx context.Context) (int64, error) {
	return r.q.CountUsers(ctx)
}

// UpdateUserEmailVerified marks the user's email verified at the given time,
// only while it is still email (the address the caller proved).
func (r *Repo) UpdateUserEmailVerified(ctx context.Context, userID, email string, verifiedAt time.Time) error {
	ms := verifiedAt.UnixMilli()
	return r.q.UpdateUserEmailVerified(ctx, platformsqlc.UpdateUserEmailVerifiedParams{
		EmailVerifiedAt: &ms,
		UpdatedAt:       ms,
		ID:              userID,
		Email:           email,
	})
}

// DeleteUser deletes a user and, with it, their sessions. Their memberships
// and API tokens must be gone first.
func (r *Repo) DeleteUser(ctx context.Context, id string) error {
	return r.q.DeleteUser(ctx, id)
}

func toDomainUser(row platformsqlc.User) domain.User {
	return domain.User{
		ID:              row.ID,
		Name:            row.Name,
		Email:           row.Email,
		Image:           row.Image,
		PasswordHash:    row.PasswordHash,
		EmailVerifiedAt: nullableEpochMS(row.EmailVerifiedAt),
		CreatedAt:       epochMSToTime(row.CreatedAt),
		UpdatedAt:       epochMSToTime(row.UpdatedAt),
		OIDCIssuer:      ptr.Deref(row.OidcIssuer),
		OIDCSubject:     ptr.Deref(row.OidcSubject),
		LastActiveOrgID: ptr.Deref(row.LastActiveOrgID),

		PendingEmail:          ptr.Deref(row.PendingEmail),
		PendingEmailExpiresAt: nullableEpochMS(row.PendingEmailExpiresAt),
	}
}

// SetUserLastActiveOrg records the org userID last switched to.
func (r *Repo) SetUserLastActiveOrg(ctx context.Context, userID, orgID string) error {
	return r.q.SetUserLastActiveOrg(ctx, platformsqlc.SetUserLastActiveOrgParams{ID: userID, LastActiveOrgID: &orgID})
}
