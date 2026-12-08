package orgrepo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

func encodeOccurrences(ts []time.Time) string {
	if len(ts) == 0 {
		return "[]"
	}
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.UTC().Format(time.RFC3339Nano)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeOccurrences(s string) []time.Time {
	if s == "" || s == "[]" {
		return []time.Time{}
	}
	var raw []string
	if err := json.Unmarshal([]byte(s), &raw); err != nil {
		return []time.Time{}
	}
	out := make([]time.Time, 0, len(raw))
	for _, r := range raw {
		if t, err := time.Parse(time.RFC3339Nano, r); err == nil {
			out = append(out, t.UTC())
		}
	}
	return out
}

// NotificationRetention is how long an inbox row lives after its last
// occurrence. Older rows are dropped whenever a new one is inserted.
const NotificationRetention = 90 * 24 * time.Hour

// InsertNotification creates a fresh inbox row (count 1, unread).
func (r *Repo) InsertNotification(ctx context.Context, n domain.Notification) (domain.Notification, error) {
	row, err := r.q.InsertNotification(ctx, orgsqlc.InsertNotificationParams{
		OrgID:          r.orgID,
		ID:             n.ID,
		Fingerprint:    n.Fingerprint,
		Kind:           n.Kind,
		Severity:       n.Severity,
		TaskName:       n.TaskName,
		TaskID:         n.TaskID,
		ExecutionID:    n.ExecutionID,
		RunnerID:       n.RunnerID,
		Title:          n.Title,
		Body:           n.Body,
		Count:          int64(maxInt(n.Count, 1)),
		Occurrences:    encodeOccurrences(n.Occurrences),
		CreatedAt:      timeToEpochMS(n.CreatedAt),
		LastOccurredAt: timeToEpochMS(n.LastOccurredAt),
	})
	if err != nil {
		return domain.Notification{}, err
	}
	// Best-effort: a failed purge is retried by the next new inbox row.
	_ = r.q.DeleteNotificationsBefore(ctx, orgsqlc.DeleteNotificationsBeforeParams{OrgID: r.orgID, LastOccurredAt: timeToEpochMS(n.CreatedAt.Add(-NotificationRetention))})
	return toDomainNotification(row), nil
}

// GetNotificationByID fetches one row. core.ErrNotFound when absent.
func (r *Repo) GetNotificationByID(ctx context.Context, id string) (domain.Notification, error) {
	row, err := r.q.GetNotificationByID(ctx, orgsqlc.GetNotificationByIDParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return domain.Notification{}, mapNotFound(err)
	}
	return toDomainNotification(row), nil
}

// GetLatestNotificationByFingerprint returns the most recent row sharing a
// fingerprint, for coalescing. core.ErrNotFound when none exists.
func (r *Repo) GetLatestNotificationByFingerprint(ctx context.Context, fp string) (domain.Notification, error) {
	row, err := r.q.GetLatestNotificationByFingerprint(ctx, orgsqlc.GetLatestNotificationByFingerprintParams{OrgID: r.orgID, Fingerprint: fp})
	if err != nil {
		return domain.Notification{}, mapNotFound(err)
	}
	return toDomainNotification(row), nil
}

// CoalesceNotification folds a repeat occurrence into an existing row: the
// caller supplies the already-trimmed occurrences ring, refreshed title/body,
// and the new activity time. core.ErrNotFound when the row vanished.
func (r *Repo) CoalesceNotification(ctx context.Context, id string, lastOccurredAt time.Time, occurrences []time.Time, title, body string) (domain.Notification, error) {
	row, err := r.q.CoalesceNotification(ctx, orgsqlc.CoalesceNotificationParams{
		OrgID:          r.orgID,
		LastOccurredAt: timeToEpochMS(lastOccurredAt),
		Occurrences:    encodeOccurrences(occurrences),
		Title:          title,
		Body:           body,
		ID:             id,
	})
	if err != nil {
		return domain.Notification{}, mapNotFound(err)
	}
	return toDomainNotification(row), nil
}

// ResolveNotifications marks the open rows of kinds about taskID (or, with
// no task, about runnerID's taskName) read for everyone as of at, until they
// repeat: an all-clear's inbox side.
func (r *Repo) ResolveNotifications(ctx context.Context, taskID, runnerID, taskName string, kinds []string, at time.Time) error {
	return r.q.ResolveNotifications(ctx, orgsqlc.ResolveNotificationsParams{
		ResolvedAt: timeToEpochMS(at),
		OrgID:      r.orgID,
		KindsJson:  encodeStringList(kinds),
		TaskID:     taskID,
		RunnerID:   runnerID,
		TaskName:   taskName,
	})
}

// PreviousRunFailed reports whether the task's last run before executionID
// that ended in an outcome failed (stopped and skipped runs are passed over).
func (r *Repo) PreviousRunFailed(ctx context.Context, taskID, executionID string) (bool, error) {
	status, err := r.q.PreviousRunStatus(ctx, orgsqlc.PreviousRunStatusParams{OrgID: r.orgID, TaskID: taskID, ID: executionID})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return domain.ExecutionStatus(status).Failed(), err
}

func toDomainNotification(row orgsqlc.Notification) domain.Notification {
	return domain.Notification{
		ID:             row.ID,
		Fingerprint:    row.Fingerprint,
		Kind:           row.Kind,
		Severity:       row.Severity,
		TaskName:       row.TaskName,
		TaskID:         row.TaskID,
		ExecutionID:    row.ExecutionID,
		RunnerID:       row.RunnerID,
		Title:          row.Title,
		Body:           row.Body,
		Count:          int(row.Count),
		Occurrences:    decodeOccurrences(row.Occurrences),
		CreatedAt:      epochMSToTime(row.CreatedAt),
		LastOccurredAt: epochMSToTime(row.LastOccurredAt),
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
