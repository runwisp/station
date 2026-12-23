package domain

import "time"

// NotifierType enumerates the supported notification channel kinds. Mirrors
// the daemon's notify channels so station is a feature superset.
type NotifierType string

const (
	NotifierInApp    NotifierType = "inapp"
	NotifierWebhook  NotifierType = "webhook"
	NotifierSlack    NotifierType = "slack"
	NotifierTelegram NotifierType = "telegram"
	NotifierDiscord  NotifierType = "discord"
	NotifierTeams    NotifierType = "teams"
	// NotifierPagerDuty opens and resolves incidents instead of sending
	// messages (see notifydelivery/incident.go).
	NotifierPagerDuty NotifierType = "pagerduty"
	NotifierNtfy      NotifierType = "ntfy"
	NotifierGotify    NotifierType = "gotify"
	NotifierPushover  NotifierType = "pushover"
	NotifierSMTP      NotifierType = "smtp"
	NotifierSendmail  NotifierType = "sendmail"
)

// Notifier is one configured notification channel for an org.
//
// Config holds non-secret fields (returned in API responses). Secrets holds
// secret-bearing fields (webhook URLs, bot tokens, SMTP password) in plaintext
// and is a service-layer working field: write-only at the API boundary. The
// notifymgmt service seals Secrets into SecretEnc before persistence and opens
// SecretEnc back into Secrets only when loading a notifier for delivery.
// SecretKeys lists which secret fields are currently set, so the UI can show
// "configured" without revealing values.
//
// SecretEnc is the secretbox-sealed JSON blob as stored in the DB. The repo
// layer round-trips it verbatim and never inspects it; only the service holds
// the key.
type Notifier struct {
	ID          string
	Type        NotifierType
	Enabled     bool
	DisplayName string
	Config      map[string]string
	Secrets     map[string]string
	SecretKeys  []string
	SecretEnc   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// Outcome of the latest outbound delivery: when one last succeeded, and
	// when and why one last failed for good (nil: never).
	LastOKAt    *time.Time
	LastErrorAt *time.Time
	LastError   string
}

// NotificationKind is the public event class. Stable across releases; matches
// the daemon's notify.Kind strings.
type NotificationKind string

const (
	KindRunSucceeded NotificationKind = "run.succeeded"
	KindRunFailed    NotificationKind = "run.failed"
	KindRunTimeout   NotificationKind = "run.timeout"
	KindRunStopped   NotificationKind = "run.stopped"
	KindRunCrashed   NotificationKind = "run.crashed"
	// KindRunRecovered: a task's run succeeded and its previous finished run
	// had failed (err, timeout, crash or missed). Raised next to run.succeeded.
	KindRunRecovered NotificationKind = "run.recovered"

	// KindRunMissed: a pending execution was reaped after the offline-backoff
	// attempts were exhausted: it never ran.
	KindRunMissed NotificationKind = "run.missed"
	// KindRunQueueFull: an execution was skipped because the task's concurrency
	// limit was reached (concurrencyBehavior=skip), or a new one was dropped
	// because its pending queue was at maxQueueSize.
	KindRunQueueFull NotificationKind = "run.queue_full"
	// KindRunLate: a run still hasn't started LateStartAfter after it was due.
	KindRunLate NotificationKind = "run.late"
	// KindRunLongRunning: a run is still going after its task's WarnAfter.
	KindRunLongRunning NotificationKind = "run.long_running"
	// KindRunStarted: an execution began running. Opt-in only: a route with
	// empty Kinds does NOT receive it (see notifydelivery.matchRoute).
	KindRunStarted NotificationKind = "run.started"
	// KindServiceFatal: a service moved into the daemon supervisor's `fatal`
	// state (restarts exhausted).
	KindServiceFatal NotificationKind = "service.fatal"
	// KindServiceDegraded: a service moved into the supervisor's `degraded`
	// state (some instances are down or restarting).
	KindServiceDegraded NotificationKind = "service.degraded"
	// KindServiceRecovered: a service that alerted fatal or degraded is
	// running again.
	KindServiceRecovered NotificationKind = "service.recovered"

	KindRunnerOffline NotificationKind = "runner.offline"
	KindRunnerOnline  NotificationKind = "runner.online"
	// KindRunnerTokenExpiring: a token a runner connects with expires within
	// two weeks.
	KindRunnerTokenExpiring NotificationKind = "runner.token_expiring"

	// KindCheckInFailed: a check-in's ping reported a non-zero exit code.
	KindCheckInFailed NotificationKind = "checkin.failed"
	// KindCheckInMissed: machines of a check-in didn't ping in time.
	KindCheckInMissed NotificationKind = "checkin.missed"
	// KindCheckInRecovered: every machine of a check-in that failed or missed
	// pings successfully again.
	KindCheckInRecovered NotificationKind = "checkin.recovered"

	// KindMachineMissed: a machine missed several check-ins, so it stopped
	// pinging as a whole. One alert, in place of one per check-in.
	KindMachineMissed NotificationKind = "checkin.machine_missed"
	// KindMachineRecovered: that machine pings again.
	KindMachineRecovered NotificationKind = "checkin.machine_recovered"

	// KindNotifyDeliveryFailed marks a system-generated in-app row raised when an
	// outbound channel (webhook/slack/…) permanently fails to deliver a
	// notification. It is deliberately ABSENT from AllNotificationKinds: users
	// cannot route on it, so it only ever lands in the in-app inbox and can never
	// feed an outbound channel, which would risk a delivery-failed→send→fail loop.
	KindNotifyDeliveryFailed NotificationKind = "notification.delivery_failed"
)

// AllNotificationKinds is the canonical enumeration for validation (the kinds a
// user may route on; KindNotifyDeliveryFailed is intentionally excluded).
var AllNotificationKinds = []NotificationKind{
	KindRunSucceeded, KindRunFailed, KindRunTimeout,
	KindRunStopped, KindRunCrashed, KindRunRecovered,
	KindRunMissed, KindRunQueueFull, KindRunLate, KindRunLongRunning, KindRunStarted, KindServiceFatal, KindServiceDegraded, KindServiceRecovered,
	KindRunnerOffline, KindRunnerOnline, KindRunnerTokenExpiring,
	KindCheckInFailed, KindCheckInMissed, KindCheckInRecovered, KindMachineMissed, KindMachineRecovered,
}

// Severity classifies how attention-worthy an event is. Order: info < warn < error.
type Severity string

const (
	SevInfo  Severity = "info"
	SevWarn  Severity = "warn"
	SevError Severity = "error"
)

// AllSeverities is the canonical enumeration for validation.
var AllSeverities = []Severity{SevInfo, SevWarn, SevError}

// NotificationRoute binds a predicate (kinds / min severity / task glob) to a
// set of notifier IDs. Empty Kinds = every kind EXCEPT the opt-in run.started;
// empty MinSeverity = all; empty TaskGlob = all; empty RunnerIDs = all runners.
type NotificationRoute struct {
	ID          string
	Enabled     bool
	Kinds       []string
	MinSeverity string
	TaskGlob    string
	RunnerIDs   []string
	NotifierIDs []string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Notification is one in-app inbox row. Repeat occurrences within the
// coalescing window fold into a single row (Count++, Occurrences ring).
type Notification struct {
	ID             string
	Fingerprint    string
	Kind           string
	Severity       string
	TaskName       string
	TaskID         string
	ExecutionID    string
	RunnerID       string // '' when the notification is not about a runner
	Title          string
	Body           string
	Count          int
	Occurrences    []time.Time
	CreatedAt      time.Time
	LastOccurredAt time.Time
	// ReadAt is when the viewer read the row since its last occurrence, or
	// when a recovery resolved it (nil while unread).
	ReadAt *time.Time
}

// Notification mute targets: a task, or a runner and every task on it.
const (
	NotificationMuteTask   = "task"
	NotificationMuteRunner = "runner"
)

// NotificationMute is a task or runner whose notifications are off: nothing
// about it is sent or added to the inbox.
type NotificationMute struct {
	Kind     string // NotificationMuteTask or NotificationMuteRunner
	TargetID string
}

// NotificationFilter narrows an inbox listing to some tasks' (any of TaskIDs)
// or one runner's rows (a runner's include its tasks'); empty fields don't
// narrow.
type NotificationFilter struct {
	TaskIDs  []string
	RunnerID string
}
