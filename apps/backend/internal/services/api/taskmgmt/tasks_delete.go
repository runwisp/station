package taskmgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// DeleteTask removes a task. FK cascades drop schedules, triggers, and
// executions. Publishes events.schedule.{orgID}.delete unconditionally so
// scheduler can drop the wake entry.
func (s *Service) DeleteTask(ctx context.Context, orgID, taskID string) error {
	var deleted domain.Task
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		// Archives first, outside the transaction (a retried closure must not
		// redo them): the cascade drops the only record of them, so a failed
		// archive delete keeps the task for a retry.
		t, err := requireTask(ctx, repo, taskID)
		if err != nil {
			return err
		}
		if err := checkDeletable(t); err != nil {
			return err
		}
		if err := s.deleteTaskArchives(ctx, repo, orgID, taskID); err != nil {
			return err
		}
		return repo.RunInTx(ctx, func(tx Repo) error {
			t, err := requireTask(ctx, tx, taskID)
			if err != nil {
				return err
			}
			if err := checkDeletable(t); err != nil {
				return err
			}
			deleted = t
			// A daemon offline now misses the service:remove below, and one
			// whose catalog hash is known skips its sync on reconnect, which
			// is where the leftover service is caught (SyncRunnerTasks'
			// phantoms). Forget the hash so every daemon of the runner syncs.
			if t.Kind.IsService() {
				if err := tx.SetRunnerTasksHash(ctx, t.RunnerID, ""); err != nil {
					return fmt.Errorf("reset tasks hash: %w", err)
				}
			}
			return tx.DeleteTask(ctx, taskID)
		})
	}); err != nil {
		return err
	}
	s.publishSchedule(ctx, msg.TopicScheduleDelete(orgID), msg.ScheduleEvent{OrgID: orgID, TaskID: taskID})
	// Tear a deleted service down on the runner so its instances don't outlive
	// the task definition. Best-effort like the other publishes: a daemon that
	// misses it is sent another when its next sync names the service.
	if deleted.Kind.IsService() {
		s.publishServiceControl(ctx, orgID, deleted.RunnerID, serviceTaskKey(deleted), "remove")
	}
	s.recordTask(ctx, orgID, "task.delete", deleted, nil)
	return nil
}

// checkDeletable refuses a task the runner's runwisp.toml still declares: the
// TOML owns it, the next sync would bring it back without its runs, and a
// service's live process would be orphaned. The operator disables it, or
// removes it from the TOML, after which it sits in the trash and can be
// deleted. Station tasks, station-declared services included, are always
// deletable.
func checkDeletable(t domain.Task) error {
	if t.Sync != nil && !t.Trashed() {
		return ErrTaskInSync
	}
	return nil
}

// deleteTaskArchives deletes the log archives of taskID's executions.
func (s *Service) deleteTaskArchives(ctx context.Context, repo Repo, orgID, taskID string) error {
	paths, err := repo.ListLogPathsByTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("list log paths: %w", err)
	}
	return s.deleteArchives(ctx, orgID, paths)
}
