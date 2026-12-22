package taskmgmt

import (
	"encoding/json"
	"reflect"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/util"
)

// syncChanged reports whether the task a sync built differs from prev beyond
// the fields every sync restamps: the update time, and the sync marker (a hash
// of the whole snapshot, so it moves whenever any other task changes).
func syncChanged(built, prev domain.Task) bool {
	built.UpdatedAt, built.Sync = prev.UpdatedAt, prev.Sync
	return !reflect.DeepEqual(built, prev)
}

// buildSyncedTask returns a fully-populated domain.Task ready for INSERT /
// UPDATE. For an existing task the previous row is the floor; the snapshot
// overlays runtime + executor fields and revives a trashed task.
//
// Field-aware stickiness: any field whose canonical key is in the previous row's
// overridden_fields keeps the station value (skipped below) instead of being
// overlaid from the TOML snapshot. A fresh insert has no overrides, so every
// field is overlaid (today's behavior). The override set rides on `prev`, so
// `t := prev` carries it through unchanged.
func buildSyncedTask(in SyncTaskInput, prev domain.Task, runnerID string, syncID *string, now time.Time, isUpdate bool) domain.Task {
	t := prev
	if !isUpdate {
		t = domain.Task{
			ID:       util.NewULID(),
			RunnerID: runnerID,
		}
	}
	keep := func(key string) bool { return slices.Contains(t.OverriddenFields, key) }
	// The TOML's failures never reach the station (the daemon classifies with
	// them itself), so the TOML value is "none": a Station list survives only
	// as an override. That also drops the list of a Station task a TOML task of
	// the same name adopts.
	if !keep(overrideFailures) {
		t.Failures = nil
	}

	// Name is the sync identity key (matched against the TOML snapshot), never
	// overridable; everything else is overlaid only when not pinned by the operator.
	t.Name = in.Name
	// Not overridable: it is a fact about where the TOML task came from.
	t.ComposeService = in.ComposeService
	// Not overridable: the daemon enforces it whatever the station says.
	t.NoManualTrigger = in.ManualTrigger != nil && !*in.ManualTrigger
	overlay(keep(overrideGroup), &t.Group, in.Group)
	overlay(keep(overrideDescription), &t.Description, in.Description)
	overlay(keep(overrideDistribution), &t.Distribution, in.Distribution)
	overlay(keep(overrideConcurrencyLimit), &t.ConcurrencyLimit, copyPtr(in.ConcurrencyLimit))
	overlay(keep(overrideConcurrencyBehavior), &t.ConcurrencyBehavior, in.ConcurrencyBehavior)
	overlay(keep(overrideMaxQueueSize), &t.MaxQueueSize, copyPtr(in.MaxQueueSize))
	overlay(keep(overrideRestartPolicy), &t.RestartPolicy, in.RestartPolicy)
	overlay(keep(overrideRetryDelay), &t.RetryDelay, copyPtr(in.RetryDelay))
	overlay(keep(overrideRetryBackoff), &t.RetryBackoff, copyPtr(in.RetryBackoff))
	overlay(keep(overrideMaxRetries), &t.MaxRetries, copyPtr(in.MaxRetries))
	overlay(keep(overrideTimeout), &t.Timeout, copyPtr(in.Timeout))
	if !keep(overrideEnv) {
		// Station secrets live only under the env override.
		t.Env, t.Secrets = in.Env, nil
	}
	t.TOMLSecretNames = in.SecretNames
	overlay(keep(overrideGracefulStop), &t.GracefulStop, copyPtr(in.GracefulStop))
	if !keep(overrideLogMaxSize) && in.LogMaxSize != nil {
		v := *in.LogMaxSize
		t.LogMaxSize = &v
	}
	overlay(keep(overrideLogOnFull), &t.LogOnFull, in.LogOnFull)
	if !keep(overridePriority) && in.Priority != nil {
		t.Priority = *in.Priority
	}
	// The station is authoritative: a runner-synced task's canonical script is a
	// config reference to the runner-local task, regardless of the fully-
	// resolved def the daemon ships in `in.Script`. This is robust to mixed
	// daemon versions. When script is overridden,
	// the station keeps the operator's resolved exec def (carried through on `t`)
	// so dispatch runs it directly instead of the config reference. ResolvedScript
	// always tracks the daemon's current resolved def to power the dashboard
	// preview, refreshed every sync regardless of override.
	if !keep(overrideScript) {
		t.Script = configScript(in.Name)
	}
	t.ResolvedScript = in.Script
	t.Sync = syncID
	if !keep(overrideEnabled) {
		if in.Enabled != nil {
			t.Enabled = *in.Enabled
		} else if !isUpdate {
			t.Enabled = true
		}
	}
	t.DeletedAt = nil
	// The snapshot is what an override resets to (see ClearTaskOverrides).
	// SyncTaskInput is plain data, so the marshal cannot fail.
	t.TOMLSnapshot, _ = json.Marshal(in)
	if !keep(overrideInputDefinition) && in.InputDefinition != nil {
		t.InputDefinition = in.InputDefinition
	}
	if !keep(overrideInputValues) && in.InputValues != nil {
		t.InputValues = in.InputValues
	}
	// Scheduler knobs are overlaid only when the daemon sent them, so an older
	// daemon (which never does) leaves station-authored values alone.
	if !keep(overrideCatchUp) && in.CatchUp != "" {
		t.CatchUp = in.CatchUp
	}
	if !keep(overrideMaxCatchUpRuns) && in.MaxCatchUpRuns != nil {
		t.MaxCatchUpRuns = copyPtr(in.MaxCatchUpRuns)
	}
	if !keep(overrideJitter) && in.Jitter != nil {
		t.Jitter = copyPtr(in.Jitter)
	}
	overlayServiceSyncFields(&t, in, keep)
	t.UpdatedAt = now
	return t
}

// overlay sets *dst to the snapshot's v unless the operator pinned the field.
func overlay[T any](pinned bool, dst *T, v T) {
	if !pinned {
		*dst = v
	}
}

// overlayServiceSyncFields overlays the always-on service knobs from a sync
// snapshot, honoring per-field overrides like buildSyncedTask. Kind is
// structural (only a service-aware daemon sets it) and always overlaid; the
// restart/instance knobs are skipped when pinned. desired_state is seeded from
// autostart the first time a row becomes a service (insert, or an old plain-task
// row a newer daemon now reports as a service) and is owned by ControlService
// thereafter, never reseeded.
func overlayServiceSyncFields(t *domain.Task, in SyncTaskInput, keep func(string) bool) {
	if !in.Kind.IsService() {
		// No kind means a plain task. Set even over a service row: the TOML
		// turned it into a task, or a TOML task adopted a station service.
		// Left empty, the row fails the dashboard's kind=task|service PATCH.
		t.Kind = domain.KindTask
		return
	}
	t.Kind = in.Kind
	overlay(keep(overrideInstances), &t.Instances, copyPtr(in.Instances))
	if !keep(overrideAutostart) && in.Autostart != nil {
		t.Autostart = *in.Autostart
	}
	overlay(keep(overrideRestartDelay), &t.RestartDelay, copyPtr(in.RestartDelay))
	overlay(keep(overrideRestartBackoff), &t.RestartBackoff, copyPtr(in.RestartBackoff))
	overlay(keep(overrideBackoffResetAfter), &t.BackoffResetAfter, copyPtr(in.BackoffResetAfter))
	if t.DesiredState == "" {
		t.DesiredState = initialDesiredState(t.Kind, t.Autostart)
	}
}

// configScript builds the canonical script for a runner-synced task: a
// camelCase config reference to the runner-local task by name. camelCase
// matches the dashboard's execution-def shape and the daemon's parser, so the
// blob round-trips store → execution → dispatch unchanged.
func configScript(name string) json.RawMessage {
	// json.Marshal of a fixed two-field struct cannot fail.
	raw, _ := json.Marshal(struct {
		Type     string `json:"type"`
		TaskName string `json:"taskName"`
	}{Type: "config", TaskName: name})
	return raw
}

func copyPtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
