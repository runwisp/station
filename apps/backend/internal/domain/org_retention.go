package domain

import "time"

// OrgRetention is an org's override of the station's retention defaults.
// A nil field inherits the default; 0 keeps everything.
type OrgRetention struct {
	// Runs is how many runs a task without its own retention keeps
	// (default RUNWISP_RETENTION_RUNS).
	Runs *int
	// AuditDays is how many days audit log events are kept (default
	// RUNWISP_AUDIT_RETENTION). It only ever lengthens the default
	// (AuditRetention).
	AuditDays *int
}

// MaxAuditDays bounds AuditDays, a century: past about 106,000 days the
// retention in nanoseconds wraps around to minutes, and the next audit write
// would delete nearly the whole log.
const MaxAuditDays = 36_500

// AuditRetention is how long an org keeps audit events (0: for good) given
// its override days and the station default def. The override counts only
// where it keeps events longer: the operator's default is the floor, so an
// org can't erase its own audit trail.
func AuditRetention(days *int, def time.Duration) time.Duration {
	if days == nil || def == 0 {
		return def
	}
	if *days == 0 {
		return 0
	}
	return max(AuditDaysDuration(min(*days, MaxAuditDays)), def)
}

// AuditDaysDuration is days as a duration.
func AuditDaysDuration(days int) time.Duration {
	return time.Duration(days) * 24 * time.Hour
}
