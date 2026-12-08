package orgrepo

import (
	"context"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// The inbox queries are hand-built (not sqlc) because each narrows to the
// caller's NotificationScope, whose grant lists vary in length. Only fixed
// fragments are interpolated; every value is bound.

// notificationScopeCond returns " AND (...)" keeping the rows of the
// notifications table (unqualified task_id and runner_id) that s lets the
// caller read, or "" when s is nil. A task's row needs the task scope
// (scopeCond, as the task and run lists use), a runner's row without a task
// needs the runner, and any other row stays visible.
func notificationScopeCond(p *params, s *domain.NotificationScope) string {
	if s == nil {
		return ""
	}
	tasks := "TRUE"
	if s.Tasks != nil {
		tasks = scopeCond(p, s.Tasks, "task_id")
	}
	runners := "TRUE"
	if !s.AllRunners {
		runners = scopeCond(p, &domain.TaskScope{RunnerIDs: s.RunnerIDs}, "task_id")
	}
	return " AND (CASE WHEN task_id <> '' THEN " + tasks +
		" WHEN runner_id <> '' THEN " + runners + " ELSE TRUE END)"
}

// ListNotifications returns up to limit rows scope lets the caller read and
// filter keeps, latest occurrence first, ReadAt being when userID read each
// since its last occurrence (nil while unread). before is a cursor: when non-empty, only
// rows sorting after the row with that id are returned.
func (r *Repo) ListNotifications(ctx context.Context, userID string, scope *domain.NotificationScope, filter domain.NotificationFilter, limit int, before string) ([]domain.Notification, error) {
	var p params
	where := "n.org_id = " + p.add(r.orgID)
	// On idx_notifications_task / idx_notifications_runner.
	if filter.TaskID != "" {
		where += " AND n.task_id = " + p.add(filter.TaskID)
	}
	if filter.RunnerID != "" {
		where += " AND n.runner_id = " + p.add(filter.RunnerID)
	}
	if before != "" {
		where += " AND (n.last_occurred_at, n.id) < (SELECT c.last_occurred_at, c.id FROM notifications AS c" +
			" WHERE c.org_id = n.org_id AND c.id = " + p.add(before) + ")"
	}
	where += notificationScopeCond(&p, scope)
	// A repeat re-marks a row unread, so it sorts by its latest occurrence,
	// on idx_notifications_inbox.
	query := "SELECT n.org_id, n.id, n.fingerprint, n.kind, n.severity, n.task_name, n.task_id, n.execution_id," +
		" n.title, n.body, n.count, n.occurrences, n.created_at, n.last_occurred_at, n.runner_id, r.read_at" +
		" FROM notifications AS n LEFT JOIN notification_reads AS r" +
		" ON r.org_id = n.org_id AND r.notification_id = n.id AND r.user_id = " + p.add(userID) +
		" AND r.read_at >= n.last_occurred_at" +
		" WHERE " + where + " ORDER BY n.last_occurred_at DESC, n.id DESC LIMIT " + p.add(int64(limit))
	rows, err := r.rawDB().QueryContext(ctx, query, p.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]domain.Notification, 0, limit)
	for rows.Next() {
		var n orgsqlc.Notification
		var readAt *int64
		if err := rows.Scan(&n.OrgID, &n.ID, &n.Fingerprint, &n.Kind, &n.Severity, &n.TaskName, &n.TaskID, &n.ExecutionID,
			&n.Title, &n.Body, &n.Count, &n.Occurrences, &n.CreatedAt, &n.LastOccurredAt, &n.RunnerID, &readAt); err != nil {
			return nil, err
		}
		d := toDomainNotification(n)
		d.ReadAt = nullableEpochMS(readAt)
		out = append(out, d)
	}
	return out, rows.Err()
}

// CountUnreadNotifications returns the number of rows scope lets the caller
// read that userID hasn't read.
func (r *Repo) CountUnreadNotifications(ctx context.Context, userID string, scope *domain.NotificationScope) (int64, error) {
	var p params
	query := "SELECT COUNT(*) FROM notifications AS n WHERE n.org_id = " + p.add(r.orgID) +
		" AND NOT EXISTS (SELECT 1 FROM notification_reads AS r" +
		" WHERE r.org_id = n.org_id AND r.notification_id = n.id AND r.user_id = " + p.add(userID) +
		" AND r.read_at >= n.last_occurred_at)" + notificationScopeCond(&p, scope)
	var n int64
	err := r.rawDB().QueryRowContext(ctx, query, p.args...).Scan(&n)
	return n, err
}

// markNotificationsRead marks read for userID the row id (every row when id
// is empty) that scope lets the caller read, returning how many it marked.
func (r *Repo) markNotificationsRead(ctx context.Context, userID string, scope *domain.NotificationScope, id string, at time.Time) (int64, error) {
	var p params
	where := "n.org_id = " + p.add(r.orgID)
	if id != "" {
		where += " AND n.id = " + p.add(id)
	}
	where += notificationScopeCond(&p, scope)
	query := "INSERT INTO notification_reads (org_id, user_id, notification_id, read_at)" +
		" SELECT n.org_id, " + p.add(userID) + "::text, n.id, " + p.add(timeToEpochMS(at)) + "::bigint" +
		" FROM notifications AS n WHERE " + where +
		" ON CONFLICT (org_id, user_id, notification_id) DO UPDATE SET read_at = EXCLUDED.read_at"
	res, err := r.rawDB().ExecContext(ctx, query, p.args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MarkNotificationRead marks a row read for userID. Returns core.ErrNotFound
// when the row does not exist or is out of scope, so its existence never
// leaks past the scope.
func (r *Repo) MarkNotificationRead(ctx context.Context, userID string, scope *domain.NotificationScope, id string, at time.Time) error {
	n, err := r.markNotificationsRead(ctx, userID, scope, id, at)
	if err != nil {
		return err
	}
	if n == 0 {
		return core.ErrNotFound
	}
	return nil
}

// MarkAllNotificationsRead marks every row scope lets the caller read as read
// for userID.
func (r *Repo) MarkAllNotificationsRead(ctx context.Context, userID string, scope *domain.NotificationScope, at time.Time) error {
	_, err := r.markNotificationsRead(ctx, userID, scope, "", at)
	return err
}

// MarkNotificationUnread clears userID's read mark. core.ErrNotFound when the
// row is gone or out of scope.
func (r *Repo) MarkNotificationUnread(ctx context.Context, userID string, scope *domain.NotificationScope, id string) error {
	var p params
	query := "SELECT EXISTS (SELECT 1 FROM notifications WHERE org_id = " + p.add(r.orgID) +
		" AND id = " + p.add(id) + notificationScopeCond(&p, scope) + ")"
	var ok bool
	if err := r.rawDB().QueryRowContext(ctx, query, p.args...).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return core.ErrNotFound
	}
	return r.q.DeleteNotificationRead(ctx, orgsqlc.DeleteNotificationReadParams{OrgID: r.orgID, UserID: userID, NotificationID: id})
}
