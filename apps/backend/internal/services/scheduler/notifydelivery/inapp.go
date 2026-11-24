package notifydelivery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// deliverInApp writes the event to the per-org in-app inbox, coalescing into the
// latest same-fingerprint row when one exists inside the window. Unlike outbound
// coalescing (a dedup counter, drops the tail), in-app records EVERY occurrence:
// either a fresh row or a fold that bumps Count + the occurrence ring. After the
// write it publishes a best-effort inbox event so live SSE viewers update.
func (c *Consumer) deliverInApp(ctx context.Context, repo Repo, de deliveryEvent) error {
	now := c.clock.Now().UTC()
	fp := de.fingerprint()

	latest, err := repo.GetLatestNotificationByFingerprint(ctx, fp)
	switch {
	case err == nil && now.Sub(latest.LastOccurredAt) < c.window:
		occ := appendOccurrence(latest.Occurrences, now)
		updated, err := repo.CoalesceNotification(ctx, latest.ID, now, occ, de.title(), strings.Join(de.summary(), "\n"))
		if err != nil {
			if errors.Is(err, core.ErrNotFound) {
				// Row vanished between read and write (retention/delete): treat
				// as a fresh insert.
				return c.insertInApp(ctx, repo, de, now)
			}
			return err
		}
		return c.publishInbox(ctx, de.OrgID, updated)
	case err == nil, errors.Is(err, core.ErrNotFound):
		// Either no row at all, or the latest is outside the window: new row.
		return c.insertInApp(ctx, repo, de, now)
	default:
		return err
	}
}

func (c *Consumer) insertInApp(ctx context.Context, repo Repo, de deliveryEvent, now time.Time) error {
	inserted, err := repo.InsertNotification(ctx, domain.Notification{
		ID:             c.idFunc(),
		Fingerprint:    de.fingerprint(),
		Kind:           string(de.Kind),
		Severity:       string(de.Severity),
		TaskName:       de.TaskName,
		TaskID:         de.TaskID,
		ExecutionID:    de.ExecutionID,
		RunnerID:       de.RunnerID,
		Title:          de.title(),
		Body:           strings.Join(de.summary(), "\n"),
		Count:          1,
		Occurrences:    []time.Time{now},
		CreatedAt:      now,
		LastOccurredAt: now,
	})
	if err != nil {
		return err
	}
	return c.publishInbox(ctx, de.OrgID, inserted)
}

// publishInbox emits the live inbox event. Read state is per user, so the
// SSE handler fills in each viewer's unread total. A publish failure is
// non-fatal: the persisted row already exists, so the viewer converges on its
// next poll/reload.
func (c *Consumer) publishInbox(ctx context.Context, orgID string, n domain.Notification) error {
	if c.publisher == nil {
		return nil
	}
	ev := msg.NotificationInboxEvent{
		OrgID:          orgID,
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
		Count:          n.Count,
		CreatedAt:      n.CreatedAt.UnixMilli(),
		LastOccurredAt: n.LastOccurredAt.UnixMilli(),
	}
	return c.publisher.Publish(ctx, msg.TopicNotificationInbox(orgID), ev)
}

