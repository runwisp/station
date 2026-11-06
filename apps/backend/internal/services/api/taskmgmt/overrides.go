package taskmgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// Canonical override field keys. Each names a field buildSyncedTask overlays
// from the daemon's TOML snapshot; when an operator sets it to something other
// than the TOML value via UpdateTask the key is recorded in
// tasks.overridden_fields, and buildSyncedTask then keeps the station value
// for that field on every later sync (sticky) until the key is cleared via
// ClearTaskOverrides. Keys mirror the JSON field names the dashboard
// PATCHes so the "overridden" indicator and the clear action speak the same
// vocabulary. The running/stopped dimension is owned by desired_state and never
// appears here.
const (
	overrideGroup               = "group"
	overrideDescription         = "description"
	overrideDistribution        = "distribution"
	overrideConcurrencyLimit    = "concurrencyLimit"
	overrideConcurrencyBehavior = "concurrencyBehavior"
	overrideMaxQueueSize        = "maxQueueSize"
	overrideRestartPolicy       = "restartPolicy"
	overrideRetryDelay          = "retryDelay"
	overrideRetryBackoff        = "retryBackoff"
	overrideMaxRetries          = "maxRetries"
	overrideTimeout             = domain.OverrideTimeout
	overrideEnv                 = domain.OverrideEnv
	overrideGracefulStop        = domain.OverrideGracefulStop
	overrideLogMaxSize          = domain.OverrideLogMaxSize
	overrideLogOnFull           = domain.OverrideLogOnFull
	overridePriority            = "priority"
	overrideScript              = domain.OverrideScript
	overrideEnabled             = "enabled"
	overrideInputDefinition     = "inputDefinition"
	overrideInputValues         = "inputValues"
	overrideSchedules           = "schedules"
	overrideInstances           = "instances"
	overrideAutostart           = "autostart"
	overrideRestartDelay        = "restartDelay"
	overrideRestartBackoff      = "restartBackoff"
	overrideBackoffResetAfter   = "backoffResetAfter"
	overrideCatchUp             = "catchUp"
	overrideMaxCatchUpRuns      = "maxCatchUpRuns"
	overrideJitter              = "jitter"
	overrideFailures            = domain.OverrideFailures
)

// overrideFields reads the task field each override key pins. Comparing two
// tasks through it tells which fields differ (see diffOverrides).
var overrideFields = map[string]func(domain.Task) any{
	overrideGroup:               func(t domain.Task) any { return t.Group },
	overrideDescription:         func(t domain.Task) any { return t.Description },
	overrideDistribution:        func(t domain.Task) any { return t.Distribution },
	overrideConcurrencyLimit:    func(t domain.Task) any { return t.ConcurrencyLimit },
	overrideConcurrencyBehavior: func(t domain.Task) any { return t.ConcurrencyBehavior },
	overrideMaxQueueSize:        func(t domain.Task) any { return t.MaxQueueSize },
	overrideRestartPolicy:       func(t domain.Task) any { return t.RestartPolicy },
	overrideRetryDelay:          func(t domain.Task) any { return t.RetryDelay },
	overrideRetryBackoff:        func(t domain.Task) any { return t.RetryBackoff },
	overrideMaxRetries:          func(t domain.Task) any { return t.MaxRetries },
	overrideTimeout:             func(t domain.Task) any { return t.Timeout },
	overrideEnv:                 func(t domain.Task) any { return emptyMapNil(t.Env) },
	overrideGracefulStop:        func(t domain.Task) any { return t.GracefulStop },
	overrideLogMaxSize:          func(t domain.Task) any { return t.LogMaxSize },
	overrideLogOnFull:           func(t domain.Task) any { return t.LogOnFull },
	overridePriority:            func(t domain.Task) any { return t.Priority },
	overrideScript:              func(t domain.Task) any { return jsonValue(t.Script) },
	overrideEnabled:             func(t domain.Task) any { return t.Enabled },
	overrideInputDefinition:     func(t domain.Task) any { return jsonValue(mustJSON(t.InputDefinition)) },
	overrideInputValues:         func(t domain.Task) any { return emptyMapNil(t.InputValues) },
	overrideInstances:           func(t domain.Task) any { return t.Instances },
	overrideAutostart:           func(t domain.Task) any { return t.Autostart },
	overrideRestartDelay:        func(t domain.Task) any { return t.RestartDelay },
	overrideRestartBackoff:      func(t domain.Task) any { return t.RestartBackoff },
	overrideBackoffResetAfter:   func(t domain.Task) any { return t.BackoffResetAfter },
	overrideCatchUp:             func(t domain.Task) any { return t.CatchUp },
	overrideMaxCatchUpRuns:      func(t domain.Task) any { return t.MaxCatchUpRuns },
	overrideJitter:              func(t domain.Task) any { return t.Jitter },
	overrideFailures:            func(t domain.Task) any { return emptySliceNil(t.Failures) },
}

// differingFields lists the override keys whose field differs between a and b.
func differingFields(a, b domain.Task) []string {
	var keys []string
	for key, get := range overrideFields {
		if !reflect.DeepEqual(get(a), get(b)) {
			keys = append(keys, key)
		}
	}
	return keys
}

// tomlSnapshot decodes the task's stored TOML entry; ok is false for a
// Station task, or a TOML task no sync has stored one for yet (rows from
// before snapshots existed, until the daemon next syncs).
func tomlSnapshot(t domain.Task) (SyncTaskInput, bool) {
	var in SyncTaskInput
	if t.Sync == nil || len(t.TOMLSnapshot) == 0 || json.Unmarshal(t.TOMLSnapshot, &in) != nil {
		return SyncTaskInput{}, false
	}
	return in, true
}

// tomlBase is t as its TOML entry alone makes it: every field overlaid, none
// pinned.
func tomlBase(t domain.Task, snap SyncTaskInput) domain.Task {
	t.OverriddenFields = nil
	return buildSyncedTask(snap, t, t.RunnerID, t.Sync, t.UpdatedAt, true)
}

// diffOverrides is the override set of a TOML task after an edit: the fields
// whose value differs from the TOML's, so saving an untouched form pins
// nothing and setting a field back to its TOML value un-pins it. schedules is
// the edit's schedule set (nil: not edited, the pin stays as it was). Without
// a stored snapshot the TOML values are unknown: the fields the edit changed
// are added to the previous set instead.
func diffOverrides(prev, patched domain.Task, schedules *[]ScheduleInput, prevSchedules []domain.Schedule) []string {
	snap, ok := tomlSnapshot(prev)
	if !ok {
		keys := differingFields(patched, prev)
		if schedules != nil && !sameScheduleSet(*schedules, schedulesAsInput(prevSchedules)) {
			keys = append(keys, overrideSchedules)
		}
		return unionOverrides(prev.OverriddenFields, keys)
	}
	keys := differingFields(patched, tomlBase(patched, snap))
	switch {
	case schedules != nil:
		if !sameScheduleSet(*schedules, snap.Schedules) {
			keys = append(keys, overrideSchedules)
		}
	case hasOverride(prev, overrideSchedules):
		keys = append(keys, overrideSchedules)
	}
	return unionOverrides(nil, keys)
}

// sameScheduleSet compares two schedule sets the way replaceSchedules
// matches rows: by cron, timezone, enabled and input values, order-blind.
func sameScheduleSet(a, b []ScheduleInput) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[string]int, len(a))
	for _, s := range a {
		count[scheduleKey(s)]++
	}
	for _, s := range b {
		k := scheduleKey(s)
		if count[k] == 0 {
			return false
		}
		count[k]--
	}
	return true
}

func scheduleKey(s ScheduleInput) string {
	row := newScheduleRow("", s, false, time.Time{})
	return fmt.Sprintf("%s|%s|%t|%s", row.Cron, row.Timezone, row.Enabled, mustJSON(emptyMapNil(row.InputValues)))
}

func schedulesAsInput(rows []domain.Schedule) []ScheduleInput {
	out := make([]ScheduleInput, len(rows))
	for i, r := range rows {
		enabled := r.Enabled
		out[i] = ScheduleInput{Cron: r.Cron, Timezone: r.Timezone, InputValues: r.InputValues, Enabled: &enabled}
	}
	return out
}

