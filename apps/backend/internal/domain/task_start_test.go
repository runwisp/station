package domain

import (
	"testing"
	"time"
)

// Disabling a task stops only its cron and trigger-chain starts; a trashed
// task or a service never starts a run.
func TestTaskStartRules(t *testing.T) {
	disabled := Task{}
	cron := Execution{TriggeredBy: TriggerCodeSchedule}
	if disabled.RunsAutomatically() || disabled.MayStart(cron) {
		t.Error("a disabled task must not start cron runs")
	}
	if !disabled.MayStart(Execution{TriggeredBy: TriggerCodeManual}) || !disabled.MayStart(Execution{TriggeredBy: TriggerCodeSchedule, RetryAttempt: 1}) {
		t.Error("a disabled task must still start manual runs and retries")
	}
	trashed := Task{Enabled: true, DeletedAt: &time.Time{}}
	service := Task{Enabled: true, Kind: KindService}
	for _, task := range []Task{trashed, service} {
		if task.CanStartRuns() || task.MayStart(Execution{TriggeredBy: TriggerCodeManual}) {
			t.Errorf("%+v must never start a run", task)
		}
	}
}
