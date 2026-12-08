package notifydelivery

import (
	"cmp"
	"context"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

const (
	// defaultWindow is the coalescing window: repeats of the same fingerprint
	// within it fold together (outbound suppressed below everyN; in-app rows
	// merged). Matches the daemon's default coalescing horizon.
	defaultWindow = 5 * time.Minute
	// defaultEveryN delivers every Nth repeat within the window (1 = first only,
	// then suppress until the window resets). Bounds chat-channel spam.
	defaultEveryN = 10
	// maxOccurrences caps the in-app occurrence ring so a hot fingerprint cannot
	// grow the stored JSON without bound.
	maxOccurrences = 50
	// sentMarkerTTL bounds how long a per-(execution, sink) delivery marker
	// lives. It only needs to outlast the redelivery span of one queued message
	// (AckWait × MaxDeliver), so a generous fixed window is plenty; the markers
	// self-expire and never accumulate.
	sentMarkerTTL = 15 * time.Minute
	// inAppSink is the sink token used in the per-(execution, sink) delivery
	// marker for the in-app inbox write (outbound sinks use the notifier id).
	inAppSink = "inapp"
)

// MaxDeliver is the notification queue's per-message delivery cap. It is the
// single source of truth shared by the queue consumer config (how many times
// the queue redelivers) and Handle (which delivery is the last, and so the one
// that surfaces a permanent delivery failure to the in-app inbox). The two MUST
// agree, or a delivery-failed row would either never appear or appear early and
// abort still-viable retries.
const MaxDeliver = 5

// Repo is the per-org slice the consumer needs: the routes + notifiers to fan
// out, plus the in-app inbox writes. Satisfied by *orgrepo.Repo.
type Repo interface {
	ListNotificationRoutes(ctx context.Context) ([]domain.NotificationRoute, error)
	// IsNotificationMuted reports whether the task or runner (either may be
	// empty) has notifications off.
	IsNotificationMuted(ctx context.Context, taskID, runnerID string) (bool, error)
	ListNotifiers(ctx context.Context) ([]domain.Notifier, error)
	GetLatestNotificationByFingerprint(ctx context.Context, fp string) (domain.Notification, error)
	CoalesceNotification(ctx context.Context, id string, lastOccurredAt time.Time, occurrences []time.Time, title, body string) (domain.Notification, error)
	InsertNotification(ctx context.Context, n domain.Notification) (domain.Notification, error)
	RecordNotifierDelivery(ctx context.Context, id string, at time.Time, deliveryErr error) error
	// ResolveNotifications marks the open inbox rows of kinds about the task
	// (without one: the runner's taskName) read for everyone until they repeat.
	ResolveNotifications(ctx context.Context, taskID, runnerID, taskName string, kinds []string, at time.Time) error
	// PreviousRunFailed reports whether the task's last run before
	// executionID that ended in an outcome failed.
	PreviousRunFailed(ctx context.Context, taskID, executionID string) (bool, error)
}

// RepoFor opens the per-org Repo. The returned closer MUST be invoked.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (Repo, func(), error)
}

// Coalescer is the outbound coalescing counter port (atomic increment with an
// expiry window), injected so this business package needs no store-specific
// import. Returns the running count for key within the window.
type Coalescer interface {
	Coalesce(ctx context.Context, key string, window time.Duration) (int64, error)
}

// SentStore records and checks per-(execution, sink) delivery markers so a
// queue redelivery does not re-notify a sink that was already served on a
// prior delivery.
type SentStore interface {
	WasSent(ctx context.Context, key string) (bool, error)
	MarkSent(ctx context.Context, key string, ttl time.Duration) error
}

// Deliverer is the outbound channel-send port (HTTP/SMTP), injected so this
// business package needs no transport import. fields is the notifier's config
// merged with its opened secrets.
type Deliverer interface {
	Deliver(ctx context.Context, orgID string, n domain.Notifier, fields map[string]string, sev domain.Severity, title, body string) error
}

// Consumer drains the notification queue (events.notification.*.raised),
// derives kind/severity, matches the org's routes, coalesces, and fans out to
// the configured channels. It holds no delivery state of its own: outbound
// coalescing + per-sink delivery markers live in the dedup store, the in-app
// inbox in the per-org DB.
type Consumer struct {
	repos      RepoFor
	box        *secretbox.Box
	coalescer  Coalescer
	deliverer  Deliverer
	sent       SentStore
	publisher  core.EventPublisher
	clock      timex.Clock
	logger     *slog.Logger
	dash       *dashurl.URL
	window     time.Duration
	everyN     int
	sentTTL    time.Duration
	maxDeliver int
	idFunc     func() string
}

// Deps groups Consumer constructor arguments. Window/EveryN fall back to the
// defaults when zero; Box may be a disabled secretbox (outbound channels that
// need a secret then error at delivery, in-app still works). Sent is the
// per-sink redelivery-dedup store.
type Deps struct {
	Repos     RepoFor
	Box       *secretbox.Box
	Coalescer Coalescer
	Deliverer Deliverer
	Sent      SentStore
	Publisher core.EventPublisher
	Clock     timex.Clock
	Logger    *slog.Logger
	// DashURL is the dashboard base for execution deep links in notification
	// bodies; nil or unresolved leaves the link line out.
	DashURL *dashurl.URL
	Window  time.Duration
	EveryN  int
	// MaxDeliver overrides the queue's delivery cap (defaults to MaxDeliver).
	// Tests set it low to exercise the final-attempt delivery-failure surface.
	MaxDeliver int
}

// New builds a Consumer, filling defaults for the optional knobs.
func New(d Deps) *Consumer {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	clock := d.Clock
	if clock == nil {
		clock = timex.System()
	}
	box := d.Box
	if box == nil {
		box, _ = secretbox.New(nil)
	}
	window := d.Window
	if window <= 0 {
		window = defaultWindow
	}
	everyN := d.EveryN
	if everyN <= 0 {
		everyN = defaultEveryN
	}
	maxDeliver := d.MaxDeliver
	if maxDeliver <= 0 {
		maxDeliver = MaxDeliver
	}
	return &Consumer{
		repos:      d.Repos,
		box:        box,
		coalescer:  d.Coalescer,
		deliverer:  d.Deliverer,
		sent:       d.Sent,
		publisher:  d.Publisher,
		clock:      clock,
		logger:     logger,
		dash:       d.DashURL,
		window:     window,
		everyN:     everyN,
		sentTTL:    sentMarkerTTL,
		maxDeliver: maxDeliver,
		idFunc:     func() string { return ulid.Make().String() },
	}
}

// Handle is the queue-consumer entrypoint for one queued message. It decodes
// the raised event, derives whether this is a redelivery (NumDelivered > 1),
// and runs the delivery. A non-nil return Naks the message so the queue
// redelivers it (transient failure); nil Acks it. A malformed payload is
// ack-dropped: redelivery cannot fix it.
func (c *Consumer) Handle(ctx context.Context, m core.InboundMessage) error {
	var ev msg.NotificationRaisedEvent
	if err := wire.Decode(m.Data, &ev); err != nil {
		c.logger.Warn("notifydelivery: drop malformed raised event", "topic", m.Topic, "err", err)
		return nil
	}
	redelivery := m.NumDelivered > 1
	// finalAttempt: the queue will not redeliver after this one, so a still-failing
	// outbound sink is permanently failed: surface it to the in-app inbox here
	// rather than let it vanish silently. NumDelivered is 1-based.
	finalAttempt := m.NumDelivered >= c.maxDeliver
	return c.handle(ctx, ev, redelivery, finalAttempt)
}

// handle processes one raised event: derive kind/severity, match routes, then
// deliver per matched notifier (in-app once; outbound coalesced). Each sink is
// guarded by a per-(execution, sink) marker so a redelivery re-attempts only
// the sinks that failed last time. Returns the first retriable error seen
// (transient repo / channel-send failure) so the caller Naks and the queue
// redelivers: permanent errors (bad config, sealed secret) are logged and
// treated as served instead of poison-looping.
func (c *Consumer) handle(ctx context.Context, ev msg.NotificationRaisedEvent, redelivery, finalAttempt bool) error {
	kind, sev, ok := kindSeverityFor(ev)
	if !ok {
		return nil // non-terminal/unmapped status: nothing to notify
	}

	repo, closeFn, err := c.repos.Open(ctx, ev.OrgID)
	if err != nil {
		return err
	}
	defer closeFn()

	// A task or runner with notifications off is skipped, the inbox included.
	if muted, err := repo.IsNotificationMuted(ctx, ev.TaskID, ev.RunnerID); err != nil || muted {
		return err
	}

	err = c.deliver(ctx, repo, ev, kind, sev, redelivery, finalAttempt)
	// A success right after a failed run is also the task's all-clear, with
	// its own redelivery markers: deliveries are tracked per (event, sink).
	if kind == domain.KindRunSucceeded && ev.TaskID != "" {
		failed, ferr := repo.PreviousRunFailed(ctx, ev.TaskID, ev.ExecutionID)
		if ferr != nil {
			return cmp.Or(err, ferr)
		}
		if failed {
			rec := ev
			rec.EventID += "|recovered"
			err = cmp.Or(err, c.deliver(ctx, repo, rec, domain.KindRunRecovered, domain.SevInfo, redelivery, finalAttempt))
		}
	}
	return err
}

// deliver fans one event out as kind: an all-clear first resolves the inbox
// rows it clears (routed or not), then every matching route's channels get it.
func (c *Consumer) deliver(ctx context.Context, repo Repo, ev msg.NotificationRaisedEvent, kind domain.NotificationKind, sev domain.Severity, redelivery, finalAttempt bool) error {
	if kinds := resolves[kind]; kinds != nil {
		if err := repo.ResolveNotifications(ctx, ev.TaskID, ev.RunnerID, ev.TaskName, kinds, c.clock.Now()); err != nil {
			return err
		}
	}
	routes, err := repo.ListNotificationRoutes(ctx)
	if err != nil {
		return err
	}
	ids := matchingNotifierIDs(routes, kind, sev, ev.TaskName, ev.RunnerID)
	if len(ids) == 0 {
		return nil
	}

	notifiers, err := repo.ListNotifiers(ctx)
	if err != nil {
		return err
	}
	byID := make(map[string]domain.Notifier, len(notifiers))
	for _, n := range notifiers {
		byID[n.ID] = n
	}

	de := deliveryEvent{
		OrgID:       ev.OrgID,
		Kind:        kind,
		Severity:    sev,
		TaskID:      ev.TaskID,
		TaskName:    ev.TaskName,
		ExecutionID: ev.ExecutionID,
		EventID:     ev.EventID,
		RunnerID:    ev.RunnerID,
		Detail:      ev.Detail,
		Status:      ev.Status,
		EndReason:   ev.EndReason,
		ExitCode:    ev.ExitCode,
		OccurredAt:  msToTime(ev.OccurredAt),
	}

	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	inappDone := false
	var inappErr error
	for _, id := range ids {
		n, found := byID[id]
		if !found || !n.Enabled {
			continue
		}
		if n.Type == domain.NotifierInApp {
			// Collapse multiple matched in-app notifiers: the inbox row is keyed
			// by fingerprint, not notifier, so one write covers them all.
			if !inappDone {
				inappDone = true
				inappErr = c.deliverInAppGuarded(ctx, repo, de)
				keep(inappErr)
			}
			// A failed write is retried by redelivery, so only success is
			// recorded.
			if inappErr == nil {
				c.recordDelivery(ctx, repo, n, nil)
			}
			continue
		}
		keep(c.deliverOutboundCoalesced(ctx, repo, n, de, redelivery, finalAttempt))
	}
	return firstErr
}

// deliverInAppGuarded writes the in-app inbox row unless this (execution, inapp)
// sink was already served on a prior delivery: making a redelivery idempotent
// (no double-counted occurrence). The marker is set only after a successful
// write, so a failed write is retried on the next delivery.
func (c *Consumer) deliverInAppGuarded(ctx context.Context, repo Repo, de deliveryEvent) error {
	key := notifySentKey(de.OrgID, de.EventID, inAppSink)
	served, err := c.wasSent(ctx, key)
	if err != nil {
		return err // transient store error: Nak and retry
	}
	if served {
		return nil
	}
	if err := c.deliverInApp(ctx, repo, de); err != nil {
		c.logger.Error("notifydelivery: in-app", "orgId", de.OrgID, "err", err)
		return err
	}
	c.markSent(ctx, key)
	return nil
}

// deliverOutboundCoalesced delivers one outbound notifier, guarded against
// redelivery so a queued retry re-sends only the sinks that failed last
// time, without re-advancing the coalescing counter.
//
//   - already-served (sent OR coalesce-suppressed on a prior delivery): skip.
//   - first delivery: run the coalescing gate (count +1); deliver, or mark-served
//     and stop when the gate suppresses this repeat.
//   - redelivery of an unserved sink: force the send (the event was already
//     counted on its first delivery: counting it again would spuriously advance the
//     every-N gate and could wrongly suppress the retry).
//
// A transient channel-send error is returned so the caller Naks → redeliver; a
// permanent config/secret error is logged and the sink marked served, so it
// does not poison-loop the whole event through the queue. A permanent failure
// (bad config, or a send that still fails on the final delivery attempt) also
// raises a delivery-failed in-app row so the operator is not left in the dark.
func (c *Consumer) deliverOutboundCoalesced(ctx context.Context, repo Repo, n domain.Notifier, de deliveryEvent, redelivery, finalAttempt bool) error {
	if c.coalescer == nil || c.deliverer == nil {
		return nil // outbound disabled (no coalescing store / sender wired)
	}
	sentKey := notifySentKey(de.OrgID, de.EventID, n.ID)
	served, err := c.wasSent(ctx, sentKey)
	if err != nil {
		return err // transient store error: Nak and retry
	}
	if served {
		return nil
	}

	count := 1 // rendered "repeated N times"; redelivery loses the exact count
	if !redelivery {
		decision, err := c.decideOutbound(ctx, de.OrgID, n.ID, de.fingerprint())
		if err != nil {
			return err
		}
		if !decision.deliver {
			// Suppressed by coalescing: mark served so a later redelivery does
			// not mistake a deliberately-dropped repeat for a failed send.
			c.markSent(ctx, sentKey)
			return nil
		}
		count = decision.count
	}

	fields, err := notifyx.Fields(n, c.box)
	if err != nil {
		// Permanent (bad config / sealed secret with no key): log, surface, and
		// mark served: redelivery can never succeed, so do not Nak-loop it.
		c.logger.Warn("notifydelivery: notifier config", "orgId", de.OrgID, "notifier", n.ID, "type", n.Type, "err", err)
		c.surfaceDeliveryFailure(ctx, repo, n, de, err)
		c.recordDelivery(ctx, repo, n, err)
		c.markSent(ctx, sentKey)
		return nil
	}
	m := de.render(count, c.dash.Get())
	if err := c.deliverer.Deliver(ctx, de.OrgID, n, fields, de.Severity, m.Title, m.Body); err != nil {
		c.logger.Warn("notifydelivery: outbound", "orgId", de.OrgID, "notifier", n.ID, "type", n.Type, "err", err)
		if finalAttempt {
			// Retries exhausted: this sink permanently failed. Surface it to the
			// in-app inbox and mark served + Ack so the queue stops looping.
			c.surfaceDeliveryFailure(ctx, repo, n, de, err)
			c.recordDelivery(ctx, repo, n, err)
			c.markSent(ctx, sentKey)
			return nil
		}
		return err // transient: Nak and retry only this unserved sink
	}
	c.recordDelivery(ctx, repo, n, nil)
	c.markSent(ctx, sentKey)
	return nil
}

// recordDelivery stores a delivery's outcome on the notifier for the
// dashboard. Best effort: a failure here must not resend the message.
func (c *Consumer) recordDelivery(ctx context.Context, repo Repo, n domain.Notifier, deliveryErr error) {
	if err := repo.RecordNotifierDelivery(ctx, n.ID, c.clock.Now(), deliveryErr); err != nil {
		c.logger.Warn("notifydelivery: record delivery status", "notifier", n.ID, "err", err)
	}
}

// wasSent reports whether a sink was already served for this event.
func (c *Consumer) wasSent(ctx context.Context, key string) (bool, error) {
	return c.sent.WasSent(ctx, key)
}

// markSent records a served sink, best-effort: a marker write failure only
// risks a future duplicate (or a re-suppressed repeat), never a lost delivery,
// so it must not Nak the message.
func (c *Consumer) markSent(ctx context.Context, key string) {
	if err := c.sent.MarkSent(ctx, key, c.sentTTL); err != nil {
		c.logger.Warn("notifydelivery: mark sent", "key", key, "err", err)
	}
}

// msToTime converts unix milliseconds to a UTC time; zero or negative is the
// zero time.
func msToTime(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}
