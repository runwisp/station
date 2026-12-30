package notifymgmt

import (
	"context"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// ListMutes returns the org's tasks and runners with notifications off.
func (s *Service) ListMutes(ctx context.Context, orgID string) ([]domain.NotificationMute, error) {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return nil, err
	}
	defer closeFn()
	return repo.ListNotificationMutes(ctx)
}

// SetMute turns notifications about a task or runner off (muted) or back on.
func (s *Service) SetMute(ctx context.Context, orgID string, m domain.NotificationMute, muted bool) error {
	if m.Kind != domain.NotificationMuteTask && m.Kind != domain.NotificationMuteRunner {
		return ErrInvalidMuteTarget
	}
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return err
	}
	defer closeFn()
	if muted { // unmuting one that is gone still tidies up
		if m.Kind == domain.NotificationMuteTask {
			_, err = repo.GetTaskByID(ctx, m.TargetID)
		} else {
			_, err = repo.GetRunnerByID(ctx, m.TargetID)
		}
		if err != nil {
			return core.NotFoundAs(err, ErrMuteTargetNotFound)
		}
	}
	if err := repo.SetNotificationMute(ctx, m, muted, s.now()); err != nil {
		return err
	}
	action := "notification.unmute"
	if muted {
		action = "notification.mute"
	}
	s.record(ctx, orgID, action, m.Kind, m.TargetID, "")
	return nil
}
