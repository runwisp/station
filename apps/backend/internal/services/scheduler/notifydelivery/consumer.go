package notifydelivery

import (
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
	ListNotifiers(ctx context.Context) ([]domain.Notifier, error)
	GetLatestNotificationByFingerprint(ctx context.Context, fp string) (domain.Notification, error)
	CoalesceNotification(ctx context.Context, id string, lastOccurredAt time.Time, occurrences []time.Time, title, body string) (domain.Notification, error)
	InsertNotification(ctx context.Context, n domain.Notification) (domain.Notification, error)
	RecordNotifierDelivery(ctx context.Context, id string, at time.Time, deliveryErr error) error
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

	routes, err := repo.ListNotificationRoutes(ctx)
	if err != nil {
		return err
	}
	ids := matchingNotifierIDs(routes, kind, sev, ev.TaskName)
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

