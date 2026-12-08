package orgrepo

import (
	"context"
	"time"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// ListNotificationMutes returns the org's muted tasks and runners.
func (r *Repo) ListNotificationMutes(ctx context.Context) ([]domain.NotificationMute, error) {
	rows, err := r.q.ListNotificationMutes(ctx, r.orgID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.NotificationMute, len(rows))
	for i, row := range rows {
		out[i] = domain.NotificationMute{Kind: row.TargetKind, TargetID: row.TargetID}
	}
	return out, nil
}

// SetNotificationMute turns a task's or runner's notifications off (muted)
// or back on. Either way it is idempotent.
func (r *Repo) SetNotificationMute(ctx context.Context, m domain.NotificationMute, muted bool, at time.Time) error {
	if !muted {
		return r.q.DeleteNotificationMute(ctx, orgsqlc.DeleteNotificationMuteParams{OrgID: r.orgID, TargetKind: m.Kind, TargetID: m.TargetID})
	}
	return r.q.InsertNotificationMute(ctx, orgsqlc.InsertNotificationMuteParams{
		OrgID: r.orgID, TargetKind: m.Kind, TargetID: m.TargetID, CreatedAt: timeToEpochMS(at),
	})
}

// IsNotificationMuted reports whether taskID or runnerID (either may be
// empty) has notifications off.
func (r *Repo) IsNotificationMuted(ctx context.Context, taskID, runnerID string) (bool, error) {
	return r.q.IsNotificationMuted(ctx, orgsqlc.IsNotificationMutedParams{OrgID: r.orgID, TaskID: taskID, RunnerID: runnerID})
}
