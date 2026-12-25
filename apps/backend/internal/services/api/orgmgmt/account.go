package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// LastOwnerError refuses an account delete while the user is the last owner
// of an org that has other members. errors.Is(err, ErrLastOwner) holds.
type LastOwnerError struct {
	OrgID   string
	OrgName string
}

func (e *LastOwnerError) Error() string {
	return fmt.Sprintf("orgmgmt: last owner of %q, which has other members", e.OrgName)
}

// Is makes errors.Is(err, ErrLastOwner) true.
func (e *LastOwnerError) Is(target error) bool { return target == ErrLastOwner }

// RecentSignIn is how recently a user without a password (one who signs in
// through single sign-on) must have signed in to delete their account or
// change their email: the age of the session stands in for re-entering a
// password.
const RecentSignIn = 10 * time.Minute

// SignedInRecently reports whether sess signed in within RecentSignIn of now.
func SignedInRecently(sess core.Session, now time.Time) bool {
	return now.Sub(sess.CreatedAt) <= RecentSignIn
}

// reauthenticate confirms the caller before a destructive change: their
// password (ErrWrongPassword), or for a user without one, a session signed in
// within RecentSignIn (ErrSignInTooOld).
func (s *Service) reauthenticate(ctx context.Context, sess core.Session, pw string) (domain.User, error) {
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return domain.User{}, fmt.Errorf("orgmgmt: reauthenticate: user: %w", err)
	}
	if user.PasswordHash == nil {
		if !SignedInRecently(sess, s.clock.Now()) {
			return domain.User{}, ErrSignInTooOld
		}
	} else if err := password.Throttle(ctx, s.attempts, user.ID); err != nil {
		return domain.User{}, err
	} else if password.Check(*user.PasswordHash, pw) != nil {
		return domain.User{}, ErrWrongPassword
	}
	return user, nil
}

// DeleteAccount deletes the caller's account after checking their password,
// or for a user without one, that the session signed in within RecentSignIn
// (ErrSignInTooOld otherwise).
// The station's operator is refused (ErrOperator) while other accounts exist:
// nobody else could open the Station page. `station set-operator` hands the
// role on.
// It is refused (*LastOwnerError) while they are the last owner of an org
// with other active members: they must make someone else an owner, or delete
// the org, first. Otherwise every org where they are the only active member
// is deleted (as DeleteOrg does), and their memberships, API tokens, sessions
// and user row go in one transaction.
func (s *Service) DeleteAccount(ctx context.Context, sess core.Session, pw string) error {
	user, err := s.reauthenticate(ctx, sess, pw)
	if err != nil {
		return err
	}
	memberships, err := s.repo.ListMembersByUser(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("orgmgmt: delete account: memberships: %w", err)
	}
	var orphaned []string
	for _, m := range memberships {
		alone, err := s.checkAccountOrg(ctx, m)
		if err != nil {
			return err
		}
		if alone {
			orphaned = append(orphaned, m.OrgID)
		}
	}

	now := s.clock.Now().UTC()
	if err := s.repo.RunInTx(ctx, func(tx Repo) error {
		if needed, err := operatorNeeded(ctx, tx, user.ID); err != nil {
			return err
		} else if needed {
			return ErrOperator
		}
		for _, orgID := range orphaned {
			if err := markOrgDeleting(ctx, tx, orgID, now); err != nil {
				return err
			}
		}
		for _, m := range memberships {
			if err := tx.DeleteMember(ctx, m.ID); err != nil {
				return err
			}
			// Re-checked here: checkAccountOrg read before the transaction.
			if err := keepsOwner(ctx, tx, m.OrgID); err != nil {
				if !errors.Is(err, ErrLastOwner) {
					return err
				}
				org, oerr := tx.GetOrganizationByID(ctx, m.OrgID)
				if oerr != nil {
					return oerr
				}
				if !org.Status.Gone() {
					return &LastOwnerError{OrgID: org.ID, OrgName: org.Name}
				}
			}
		}
		if err := tx.DeleteAPITokensByCreatorAll(ctx, user.ID); err != nil {
			return err
		}
		// Sessions go with the user row (ON DELETE CASCADE).
		return tx.DeleteUser(ctx, user.ID)
	}); err != nil {
		return fmt.Errorf("orgmgmt: delete account: %w", err)
	}
	for _, orgID := range orphaned {
		s.announceOrgDeleted(ctx, orgID)
	}
	return nil
}

// OperatorNeeded reports whether userID can't delete their account because
// they run the station and other accounts exist (ErrOperator).
func (s *Service) OperatorNeeded(ctx context.Context, userID string) (bool, error) {
	return operatorNeeded(ctx, s.repo, userID)
}

func operatorNeeded(ctx context.Context, repo Repo, userID string) (bool, error) {
	op, err := repo.InstallationOperator(ctx)
	if err != nil {
		return false, fmt.Errorf("orgmgmt: delete account: operator: %w", err)
	}
	if op != userID {
		return false, nil
	}
	users, err := repo.CountUsers(ctx)
	if err != nil {
		return false, fmt.Errorf("orgmgmt: delete account: users: %w", err)
	}
	return users > 1, nil
}

// checkAccountOrg reports whether m is the only active member of its org
// (which then goes with the account), and refuses the delete when m is the
// last owner of an org that has other members. Pending invites and deleted
// orgs need nothing.
func (s *Service) checkAccountOrg(ctx context.Context, m domain.Member) (alone bool, err error) {
	if m.Status != domain.MemberActive {
		return false, nil
	}
	org, err := s.repo.GetOrganizationByID(ctx, m.OrgID)
	if err != nil {
		return false, fmt.Errorf("orgmgmt: delete account: org: %w", err)
	}
	if org.Status.Gone() {
		return false, nil
	}
	// m is active, so fewer than two active members means m alone.
	active, err := s.repo.CountActiveMembers(ctx, m.OrgID, 2)
	if err != nil {
		return false, fmt.Errorf("orgmgmt: delete account: members: %w", err)
	}
	if active < 2 {
		return true, nil
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, m.OrgID)
	if err != nil {
		return false, fmt.Errorf("orgmgmt: delete account: roles: %w", err)
	}
	if !isOwner(m, roles) {
		return false, nil
	}
	if last, err := s.isLastOwner(ctx, m.OrgID, roles); err != nil {
		return false, fmt.Errorf("orgmgmt: delete account: %w", err)
	} else if last {
		return false, &LastOwnerError{OrgID: org.ID, OrgName: org.Name}
	}
	return false, nil
}

// AccountDeleteImpact lists what userID's account delete runs into: the orgs
// that refuse it (blockers: they are the last owner and others are active
// members) and the orgs it deletes with the account (they are the only
// active member).
func (s *Service) AccountDeleteImpact(ctx context.Context, userID string) (blockers []LastOwnerError, deleted []domain.Organization, err error) {
	memberships, err := s.repo.ListMembersByUser(ctx, userID)
	if err != nil {
		return nil, nil, fmt.Errorf("orgmgmt: delete impact: memberships: %w", err)
	}
	blockers, deleted = []LastOwnerError{}, []domain.Organization{}
	for _, m := range memberships {
		var last *LastOwnerError
		alone, err := s.checkAccountOrg(ctx, m)
		switch {
		case errors.As(err, &last):
			blockers = append(blockers, *last)
		case err != nil:
			return nil, nil, err
		case alone:
			org, err := s.repo.GetOrganizationByID(ctx, m.OrgID)
			if err != nil {
				return nil, nil, fmt.Errorf("orgmgmt: delete impact: org: %w", err)
			}
			deleted = append(deleted, org)
		}
	}
	return blockers, deleted, nil
}
