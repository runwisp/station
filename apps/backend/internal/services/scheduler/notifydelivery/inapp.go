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

// surfaceDeliveryFailure raises a system-generated in-app row when an outbound
// channel permanently fails to deliver a notification (bad config, or a send
// still failing after the last redelivery). It writes directly to the inbox
// (never through routes) so a broken channel becomes visible even when the only
// configured channel is the broken one, and can never itself trigger an outbound
// send (KindNotifyDeliveryFailed is unroutable). Coalesced per (task, notifier)
// so a storm of failures folds into one row. Best-effort: a write failure is
// logged, not returned, because the caller is already Acking a permanent failure.
func (c *Consumer) surfaceDeliveryFailure(ctx context.Context, repo Repo, n domain.Notifier, de deliveryEvent, cause error) {
	now := c.clock.Now().UTC()
	fp := deliveryFailFingerprint(de.TaskName, n.ID)
	label := n.DisplayName
	if label == "" {
		label = n.ID
	}
	title := "Notification delivery failed"
	body := fmt.Sprintf("Could not deliver the %q %s notification via %s (%s).\nLast error: %s",
		taskLabel(de.TaskName), de.Kind, label, n.Type, cause)

	if err := c.upsertDeliveryFailure(ctx, repo, de, fp, title, body, now); err != nil {
		c.logger.Warn("notifydelivery: surface delivery failure", "orgId", de.OrgID, "notifier", n.ID, "err", err)
	}
}

// upsertDeliveryFailure coalesces the delivery-failed row into the latest
// same-fingerprint row within the window, else inserts a fresh one, then
// publishes the live inbox event.
func (c *Consumer) upsertDeliveryFailure(ctx context.Context, repo Repo, de deliveryEvent, fp, title, body string, now time.Time) error {
	latest, err := repo.GetLatestNotificationByFingerprint(ctx, fp)
	if err == nil && now.Sub(latest.LastOccurredAt) < c.window {
		occ := appendOccurrence(latest.Occurrences, now)
		updated, cerr := repo.CoalesceNotification(ctx, latest.ID, now, occ, title, body)
		if cerr == nil {
			return c.publishInbox(ctx, de.OrgID, updated)
		}
		if !errors.Is(cerr, core.ErrNotFound) {
			return cerr
		}
		// Row vanished between read and write: fall through to a fresh insert.
	} else if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}

	inserted, err := repo.InsertNotification(ctx, domain.Notification{
		ID:             c.idFunc(),
		Fingerprint:    fp,
		Kind:           string(domain.KindNotifyDeliveryFailed),
		Severity:       string(domain.SevError),
		TaskName:       de.TaskName,
		TaskID:         de.TaskID,
		ExecutionID:    de.ExecutionID,
		RunnerID:       de.RunnerID,
		Title:          title,
		Body:           body,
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

// deliveryFailFingerprint keys delivery-failed rows by (task, notifier) so
// failures of the same channel for the same task fold, but distinct channels
// each get their own row.
func deliveryFailFingerprint(taskName, notifierID string) string {
	return string(domain.KindNotifyDeliveryFailed) + "|" + taskName + "|" + notifierID
}

// taskLabel gives a non-empty task label for rendered text.
func taskLabel(name string) string {
	if name == "" {
		return "task"
	}
	return name
}

// appendOccurrence adds ts to the ring, trimming to the most-recent
// maxOccurrences so a hot fingerprint can't grow the stored JSON unbounded.
func appendOccurrence(prev []time.Time, ts time.Time) []time.Time {
	out := append(prev, ts)
	if len(out) > maxOccurrences {
		out = out[len(out)-maxOccurrences:]
	}
	return out
}
