package notifydelivery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// deliverInApp writes the event to the per-org in-app inbox. Unlike outbound
// coalescing (a dedup counter, drops the tail), in-app records EVERY occurrence.
func (c *Consumer) deliverInApp(ctx context.Context, repo Repo, de deliveryEvent) error {
	return c.upsertInbox(ctx, repo, de, domain.Notification{
		Fingerprint: de.fingerprint(),
		Kind:        string(de.Kind),
		Severity:    string(de.Severity),
		Title:       de.title(),
		Body:        strings.Join(de.summary(), "\n"),
	})
}

// upsertInbox folds n into the latest same-fingerprint row when that one is
// inside the window (bumping Count and the occurrence ring), else inserts it
// as a fresh row. Either way the row is about de's task and run. After the write it publishes a
// best-effort inbox event so live SSE viewers update.
func (c *Consumer) upsertInbox(ctx context.Context, repo Repo, de deliveryEvent, n domain.Notification) error {
	now := c.clock.Now().UTC()
	n.TaskName, n.TaskID, n.ExecutionID, n.RunnerID = de.TaskName, de.TaskID, de.ExecutionID, de.RunnerID
	n.LastOccurredAt = now
	latest, err := repo.GetLatestNotificationByFingerprint(ctx, n.Fingerprint)
	if err == nil && now.Sub(latest.LastOccurredAt) < c.windowFor(de) {
		n.ID, n.Occurrences = latest.ID, appendOccurrence(latest.Occurrences, now)
		var updated domain.Notification
		updated, err = repo.CoalesceNotification(ctx, n)
		if err == nil {
			return c.publishInbox(ctx, de.OrgID, updated)
		}
		// ErrNotFound: the row vanished since the read (retention, delete).
	}
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	n.ID = c.idFunc()
	n.Count, n.Occurrences = 1, []time.Time{now}
	n.CreatedAt = now
	inserted, err := repo.InsertNotification(ctx, n)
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
	label := cmp.Or(n.DisplayName, n.ID)
	err := c.upsertInbox(ctx, repo, de, domain.Notification{
		Fingerprint: deliveryFailFingerprint(de.TaskName, n.ID),
		Kind:        string(domain.KindNotifyDeliveryFailed),
		Severity:    string(domain.SevError),
		Title:       "Notification delivery failed",
		Body: fmt.Sprintf("Could not deliver the %q %s notification via %s (%s).\nLast error: %s",
			taskLabel(de.TaskName), de.Kind, label, n.Type, cause),
	})
	if err != nil {
		c.logger.Warn("notifydelivery: surface delivery failure", "orgId", de.OrgID, "notifier", n.ID, "err", err)
	}
}

// deliveryFailFingerprint keys delivery-failed rows by (task, notifier) so
// failures of the same channel for the same task fold, but distinct channels
// each get their own row.
func deliveryFailFingerprint(taskName, notifierID string) string {
	return string(domain.KindNotifyDeliveryFailed) + "|" + taskName + "|" + notifierID
}

// taskLabel gives a non-empty task label for rendered text.
func taskLabel(name string) string { return cmp.Or(name, "task") }

// appendOccurrence adds ts to the ring, trimming to the most-recent
// maxOccurrences so a hot fingerprint can't grow the stored JSON unbounded.
func appendOccurrence(prev []time.Time, ts time.Time) []time.Time {
	out := append(prev, ts)
	if len(out) > maxOccurrences {
		out = out[len(out)-maxOccurrences:]
	}
	return out
}
