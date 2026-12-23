package taskshandlers

import (
	"math"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	runnershandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runners"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
)

// toCreateInput maps a create request's body to the service input.
func toCreateInput(in *CreateTaskInput) taskmgmt.CreateTaskInput {
	body := in.Body
	input := taskmgmt.CreateTaskInput{
		RunnerIDs:           body.RunnerIDs,
		Name:                body.Name,
		Group:               body.Group,
		Description:         body.Description,
		Distribution:        domain.Distribution(body.Distribution),
		ConcurrencyLimit:    body.ConcurrencyLimit,
		ConcurrencyBehavior: domain.ConcurrencyBehavior(body.ConcurrencyBehavior),
		MaxQueueSize:        body.MaxQueueSize,
		RestartPolicy:       domain.RestartPolicy(body.RestartPolicy),
		RetryDelay:          body.RetryDelay,
		MaxRetries:          body.MaxRetries,
		Timeout:             body.Timeout,
		WarnAfter:           body.WarnAfter,
		Env:                 body.Env,
		Secrets:             runnershandlers.SecretPatch(body.Secrets),
		CopySecretsFrom:     body.CopySecretsFrom,
		GracefulStop:        body.GracefulStop,
		LogMaxSize:          body.LogMaxSize,
		LogOnFull:           body.LogOnFull,
		LogStorage:          domain.LogStorageFromAPI(body.LogStorage),
		Failures:            body.Failures,
		CatchUp:             domain.MissedRunPolicy(body.CatchUp),
		MaxCatchUpRuns:      body.MaxCatchUpRuns,
		Jitter:              body.Jitter,
		Kind:                domain.TaskKind(body.Kind),
		Instances:           body.Instances,
		RestartDelay:        body.RestartDelay,
		BackoffResetAfter:   body.BackoffResetAfter,
		Priority:            body.Priority,
		Script:              body.Script,
		InputDefinition:     body.InputDefinition,
		InputValues:         body.InputValues,
		Enabled:             body.Enabled,
		RetentionRuns:       body.RetentionRuns,
		RetentionInterval:   msToDuration(body.RetentionInterval),
		Schedules:           toScheduleInputs(body.Schedules),
		Triggers:            toTriggerInputs(body.Triggers),
	}
	if body.Autostart != nil {
		input.Autostart = *body.Autostart
	}
	if body.RetryBackoff != nil {
		rb := domain.RetryBackoff(*body.RetryBackoff)
		input.RetryBackoff = &rb
	}
	if body.RestartBackoff != nil {
		sb := domain.ServiceRestartBackoff(*body.RestartBackoff)
		input.RestartBackoff = &sb
	}
	return input
}

// toPatch maps an update body to the service patch.
func (body UpdateTaskBody) toPatch() taskmgmt.UpdateTaskInput {
	patch := taskmgmt.UpdateTaskInput{
		RunnerID:          body.RunnerID,
		Name:              body.Name,
		Group:             body.Group,
		Description:       body.Description,
		ConcurrencyLimit:  body.ConcurrencyLimit,
		MaxQueueSize:      body.MaxQueueSize,
		RetryDelay:        body.RetryDelay,
		MaxRetries:        body.MaxRetries,
		Timeout:           body.Timeout,
		WarnAfter:         body.WarnAfter,
		Env:               body.Env,
		Secrets:           runnershandlers.SecretPatch(body.Secrets),
		GracefulStop:      body.GracefulStop,
		LogMaxSize:        body.LogMaxSize,
		LogOnFull:         body.LogOnFull,
		LogStorage:        logStoragePatch(body.LogStorage),
		Failures:          body.Failures,
		MaxCatchUpRuns:    body.MaxCatchUpRuns,
		Jitter:            body.Jitter,
		Instances:         body.Instances,
		Autostart:         body.Autostart,
		RestartDelay:      body.RestartDelay,
		BackoffResetAfter: body.BackoffResetAfter,
		Priority:          body.Priority,
		Script:            body.Script,
		InputDefinition:   body.InputDefinition,
		InputValues:       body.InputValues,
		Enabled:           body.Enabled,
		RetentionRuns:     body.RetentionRuns,
		RetentionInterval: msToDuration(body.RetentionInterval),
		Schedules:         toScheduleInputs(body.Schedules),
		Triggers:          toTriggerInputs(body.Triggers),
		Clear:             body.Clear,
	}
	if body.Distribution != nil {
		d := domain.Distribution(*body.Distribution)
		patch.Distribution = &d
	}
	if body.ConcurrencyBehavior != nil {
		cb := domain.ConcurrencyBehavior(*body.ConcurrencyBehavior)
		patch.ConcurrencyBehavior = &cb
	}
	if body.RestartPolicy != nil {
		rp := domain.RestartPolicy(*body.RestartPolicy)
		patch.RestartPolicy = &rp
	}
	if body.RetryBackoff != nil {
		rb := domain.RetryBackoff(*body.RetryBackoff)
		patch.RetryBackoff = &rb
	}
	if body.CatchUp != nil {
		cu := domain.MissedRunPolicy(*body.CatchUp)
		patch.CatchUp = &cu
	}
	if body.Kind != nil {
		k := domain.TaskKind(*body.Kind)
		patch.Kind = &k
	}
	if body.RestartBackoff != nil {
		sb := domain.ServiceRestartBackoff(*body.RestartBackoff)
		patch.RestartBackoff = &sb
	}
	return patch
}

func toScheduleInputs(in *[]ScheduleInputDTO) *[]taskmgmt.ScheduleInput {
	if in == nil {
		return nil
	}
	out := make([]taskmgmt.ScheduleInput, len(*in))
	for i, s := range *in {
		out[i] = taskmgmt.ScheduleInput{
			Cron:        s.Cron,
			Timezone:    s.Timezone,
			InputValues: s.InputValues,
			Enabled:     s.Enabled,
		}
	}
	return &out
}

func msToDuration(ms *int64) *time.Duration {
	if ms == nil {
		return nil
	}
	// Saturate instead of wrapping: a huge value must fail the range check,
	// not come out as a few minutes.
	d := time.Duration(math.MaxInt64)
	if *ms < int64(d/time.Millisecond) {
		d = time.Duration(*ms) * time.Millisecond
	}
	return &d
}

func toTriggerInputs(in *[]TriggerInputDTO) *[]taskmgmt.TriggerInput {
	if in == nil {
		return nil
	}
	out := make([]taskmgmt.TriggerInput, len(*in))
	for i, tr := range *in {
		out[i] = taskmgmt.TriggerInput{
			TargetTaskID: tr.TargetTaskID,
			Condition:    domain.TaskTriggerCondition(tr.Condition),
		}
	}
	return &out
}

// logStoragePatch maps an optional API logStorage to the patch value.
func logStoragePatch(v *string) *domain.LogStorage {
	if v == nil {
		return nil
	}
	mode := domain.LogStorageFromAPI(*v)
	return &mode
}
