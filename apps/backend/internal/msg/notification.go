package msg

// NotificationRaisedEvent is published by the scheduler when something
// notifiable happens, on events.notification.{orgID}.raised: an execution
// reaching a terminal state, or one of the explicit-Kind events (runner
// offline/online, ...). The delivery consumer derives the public Kind +
// Severity (from Status/EndReason, or from Kind when set), matches it against
// the org's routes, coalesces, and fans out to the configured channels.
//
// Published to the notification queue (at-least-once): a dropped terminal
// notification would silently lose a user-visible inbox row / outbound send, and
// the every-N outbound coalescer relies on at-least-once redelivery to retry
// only the sinks that failed. See TopicNotificationRaised.
type NotificationRaisedEvent struct {
	OrgID       string `json:"orgId"`
	TaskID      string `json:"taskId,omitempty"`
	TaskName    string `json:"taskName,omitempty"`
	ExecutionID string `json:"executionId"`
	Status      string `json:"status"`              // domain.ExecutionStatus (terminal)
	EndReason   string `json:"endReason,omitempty"` // domain.EndReason
	ExitCode    *int   `json:"exitCode,omitempty"`
	// IsFailure is the daemon's `failures` verdict for the run; nil = unknown
	// (older daemon, Station-side reconciler), severity then follows Status.
	IsFailure  *bool `json:"isFailure,omitempty"`
	FinishedAt int64 `json:"finishedAt,omitempty"` // unix ms
	OccurredAt int64 `json:"occurredAt"`           // unix ms

	// Kind is the explicit domain.NotificationKind for events that are not an
	// execution reaching a terminal state. Empty (every terminal event) means
	// "derive from Status/EndReason".
	Kind string `json:"kind,omitempty"`
	// EventID uniquely identifies the event for the per-(event, sink) redelivery
	// dedup marker: the execution id for a terminal event, a fresh ULID for an
	// explicit-Kind one (runner events have no execution; one execution can
	// raise several events).
	EventID  string `json:"eventId,omitempty"`
	RunnerID string `json:"runnerId,omitempty"`
	// CheckIns are the check-ins of the machine a machine alert is about: a
	// rule narrowed to one of them sends it too.
	CheckIns []string `json:"checkIns,omitempty"`
	// Detail is free-text body content for explicit-Kind events.
	Detail string `json:"detail,omitempty"`
	// Quiet marks an all-clear nobody is told about, as another alert took the
	// problem over: it only resolves the incidents a channel has open for it.
	Quiet bool `json:"quiet,omitempty"`
}

// NotificationInboxEvent is published on events.notification.{orgID}.inbox when
// an in-app notification row is created or coalesced (the "inapp" delivery
// channel). The API subscribes to the wildcard form, demultiplex by orgID, and
// push the row to any dashboard SSE viewers watching that org's inbox.
//
// Best-effort live signal only: the persistent record is the per-org notifications
// table. A dropped event just means the badge/list updates on the viewer's next
// poll or reload: there is no recovery path and none is needed.
//
// UnreadCount is left zero by the publisher: read state is per user, so the
// SSE handler fills in each viewer's unread total before sending, and the
// dashboard updates its bell badge without a follow-up round trip.
type NotificationInboxEvent struct {
	OrgID          string `json:"orgId"`
	ID             string `json:"id"`
	Fingerprint    string `json:"fingerprint"`
	Kind           string `json:"kind"`
	Severity       string `json:"severity"`
	TaskName       string `json:"taskName,omitempty"`
	TaskID         string `json:"taskId,omitempty"`
	ExecutionID    string `json:"executionId,omitempty"`
	RunnerID       string `json:"runnerId"` // "" when the event is not about a runner
	Title          string `json:"title"`
	Body           string `json:"body,omitempty"`
	Count          int    `json:"count"`
	CreatedAt      int64  `json:"createdAt"`      // unix ms
	LastOccurredAt int64  `json:"lastOccurredAt"` // unix ms
	UnreadCount    int64  `json:"unreadCount"`    // the viewer's unread total, filled per viewer
}
