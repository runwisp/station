package domain

import "time"

// Schedule mirrors the per-org `schedules` row.
type Schedule struct {
	ID          string
	TaskID      string
	Cron        string
	Timezone    string
	Enabled     bool
	InputValues InputValues
	FromSDK     bool
	NextRunAt   *time.Time
	UpdatedAt   time.Time
}

// TaskNextRun is a task's soonest enabled scheduled fire and the cron of the
// schedule behind it, folded into the tasks-list DTO.
type TaskNextRun struct {
	At       time.Time
	Cron     string
	Timezone string
}

// WakeCandidates are an org's time-based scheduler duties, read in one
// statement: each is the soonest instant that duty needs the worker, nil when
// it has none.
type WakeCandidates struct {
	NextRunAt     *time.Time // soonest enabled schedule tick
	DispatchAfter *time.Time // soonest pending dispatch
	RunTimeout    *time.Time // soonest dispatched/running overall deadline
	AckDeadline   *time.Time // soonest armed ack/stop deadline
	// OldestDeletedAt is the oldest trashed row's deleted_at; the purge is due
	// once the soft-delete grace has passed on top of it.
	OldestDeletedAt *time.Time
	// CheckinDue is the soonest check-in machine whose ping turns missed.
	CheckinDue *time.Time
	// AlertAt is the soonest late or long-running alert (Execution.AlertAt).
	AlertAt *time.Time
}
