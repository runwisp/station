package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// DeleteOrg deletes an org; only an owner may, after confirming it is them
// (their password, or a recent sign-in without one: see reauthenticate). The org is marked deleting and
// its API tokens are revoked in one transaction, so it drops out of listings
// and its requests are refused at once. events.org.{orgId}.deleted then has
// the hub close its connections, runner auth refuse its tokens and the
// scheduler purge its data.
func (s *Service) DeleteOrg(ctx context.Context, sess core.Session, orgID, pw string) error {
	m, err := s.repo.GetMemberByOrgUser(ctx, orgID, sess.UserID)
	if errors.Is(err, core.ErrNotFound) {
		return ErrMemberNotFound
	} else if err != nil {
		return fmt.Errorf("orgmgmt: delete org: %w", err)
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return fmt.Errorf("orgmgmt: delete org: roles: %w", err)
	}
	if !isOwner(m, roles) {
		return ErrNotOwner
	}
	if _, err := s.reauthenticate(ctx, sess, pw); err != nil {
		return err
	}
	now := s.clock.Now().UTC()
	if err := s.repo.RunInTx(ctx, func(tx Repo) error { return markOrgDeleting(ctx, tx, orgID, now) }); err != nil {
		return fmt.Errorf("orgmgmt: delete org: %w", err)
	}
	s.announceOrgDeleted(ctx, orgID)
	return nil
}

// markOrgDeleting is the synchronous half of an org delete: the status that
// hides it and refuses its requests, and the revocation of its API tokens
// (they name the org themselves, so no session check would stop them).
func markOrgDeleting(ctx context.Context, tx Repo, orgID string, now time.Time) error {
	if err := tx.SetOrganizationStatus(ctx, orgID, domain.OrgDeleting, now); err != nil {
		return err
	}
	return tx.DeleteAPITokensByOrg(ctx, orgID)
}

// announceOrgDeleted publishes events.org.{orgId}.deleted. Best-effort: a lost
// event only delays the purge to the next boot, which resumes every org still
// marked deleting.
func (s *Service) announceOrgDeleted(ctx context.Context, orgID string) {
	if s.publisher == nil {
		return
	}
	if err := s.publisher.Publish(ctx, msg.TopicOrgDeleted(orgID), msg.OrgDeletedEvent{OrgID: orgID}); err != nil && s.logger != nil {
		s.logger.Warn("orgmgmt: publish org deleted", "orgId", orgID, "err", err)
	}
}
