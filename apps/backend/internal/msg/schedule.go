package msg

// ScheduleEvent is the payload for both events.schedule.{orgID}.upsert and
// events.schedule.{orgID}.delete. Schedules are managed via task mutations
// (replace-all on every update), so the event identifies the affected task
// and lets the scheduler reconcile the org's wake.
type ScheduleEvent struct {
	OrgID  string `json:"orgId"`
	TaskID string `json:"taskId"`
}
