package taskmgmt

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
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
	overrideRestartPolicy       = domain.OverrideRestartPolicy
	overrideRetryDelay          = "retryDelay"
	overrideRetryBackoff        = "retryBackoff"
	overrideMaxRetries          = "maxRetries"
	overrideTimeout             = domain.OverrideTimeout
	overrideWarnAfter           = "warnAfter"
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
	overrideWarnAfter:           func(t domain.Task) any { return t.WarnAfter },
	// Secrets ride the env override: a TOML task with any keeps the env
	// pinned, so syncs and dispatches carry them (see DaemonKnobs). By name:
	// sealed values differ even for one plaintext, and copies can't be
	// compared by value anyway.
	overrideEnv:               func(t domain.Task) any { return [2]any{emptyMapNil(t.Env), secretNames(t.Secrets)} },
	overrideGracefulStop:      func(t domain.Task) any { return t.GracefulStop },
	overrideLogMaxSize:        func(t domain.Task) any { return t.LogMaxSize },
	overrideLogOnFull:         func(t domain.Task) any { return t.LogOnFull },
	overridePriority:          func(t domain.Task) any { return t.Priority },
	overrideScript:            func(t domain.Task) any { return jsonValue(t.Script) },
	overrideEnabled:           func(t domain.Task) any { return t.Enabled },
	overrideInputDefinition:   func(t domain.Task) any { return jsonValue(mustJSON(emptyMapNil(t.InputDefinition))) },
	overrideInputValues:       func(t domain.Task) any { return emptyMapNil(t.InputValues) },
	overrideInstances:         func(t domain.Task) any { return t.Instances },
	overrideAutostart:         func(t domain.Task) any { return t.Autostart },
	overrideRestartDelay:      func(t domain.Task) any { return t.RestartDelay },
	overrideRestartBackoff:    func(t domain.Task) any { return t.RestartBackoff },
	overrideBackoffResetAfter: func(t domain.Task) any { return t.BackoffResetAfter },
	overrideCatchUp:           func(t domain.Task) any { return t.CatchUp },
	overrideMaxCatchUpRuns:    func(t domain.Task) any { return t.MaxCatchUpRuns },
	overrideJitter:            func(t domain.Task) any { return t.Jitter },
	// Not folded like env: [] (nothing fails) differs from nil (default).
	overrideFailures: func(t domain.Task) any { return t.Failures },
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

// scheduleRows is in as rows, for comparing and showing it, never to store.
func scheduleRows(in []ScheduleInput) []domain.Schedule {
	out := make([]domain.Schedule, len(in))
	for i, s := range in {
		out[i] = newScheduleRow("", s, false, time.Time{})
	}
	return out
}

// emptyMapNil folds an empty map onto nil: the dashboard sends {} where the
// TOML has nothing, and the two mean the same.
func emptyMapNil[M ~map[string]V, V any](m M) M {
	if len(m) == 0 {
		return nil
	}
	return m
}

// jsonValue decodes raw JSON for a key-order- and whitespace-blind compare.
func jsonValue(raw json.RawMessage) any {
	var v any
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return v
}

// mustJSON marshals plain data, which cannot fail.
func mustJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// hasOverride reports whether key is in the task's override set.
func hasOverride(t domain.Task, key string) bool {
	return slices.Contains(t.OverriddenFields, key)
}

// unionOverrides merges add into existing, de-duplicating and sorting so the
// stored JSON array is deterministic (stable diffs, stable test assertions).
// Returns nil when the result is empty so the column stays NULL.
func unionOverrides(existing, add []string) []string {
	out := slices.Concat(existing, add)
	slices.Sort(out)
	return slices.Compact(out)
}

// removeOverrides drops remove from existing. An empty remove clears every key
// (revert the whole task to TOML). Returns nil when nothing remains.
func removeOverrides(existing, remove []string) []string {
	if len(remove) == 0 {
		return nil
	}
	out := slices.DeleteFunc(slices.Clone(existing), func(f string) bool { return slices.Contains(remove, f) })
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return out
}

// withScriptParams adds the parameters to a reset of the script: they were
// declared for the command it drops (see checkParamsFollowScript).
func withScriptParams(fields []string) []string {
	if !slices.Contains(fields, overrideScript) {
		return fields
	}
	return unionOverrides(fields, []string{overrideInputDefinition})
}

// ClearTaskOverrides resets fields of a TOML task to their runwisp.toml value:
// it drops their keys from the override set and re-applies the stored TOML
// snapshot, so the values change at once (schedules included, re-reconciled
// to the TOML set). An empty fields list resets every overridden field. A task
// no sync has stored a snapshot for yet only loses the markers; its fields
// revert when the daemon next syncs. Returns the task with its nested
// schedules and triggers, matching UpdateTask. The desired_state
// running/stopped dimension is owned by ControlService and is not affected.
func (s *Service) ClearTaskOverrides(ctx context.Context, orgID, taskID string, fields []string) (TaskWithChildren, error) {
	now := s.clock.Now().UTC()
	var (
		out                         TaskWithChildren
		schedulesChange, wakeChange bool
		changed                     []string
		change                      domain.TaskChange
	)
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			out, schedulesChange, wakeChange = TaskWithChildren{}, false, false // reset on a retried attempt
			existing, err := requireTask(ctx, tx, taskID)
			if err != nil {
				return err
			}
			if existing.Trashed() {
				return ErrTaskTrashed
			}
			before, err := loadChildren(ctx, tx, existing)
			if err != nil {
				return err
			}
			reset := existing
			reset.OverriddenFields = removeOverrides(existing.OverriddenFields, withScriptParams(fields))
			snap, haveSnap := tomlSnapshot(existing)
			if haveSnap {
				reset = buildSyncedTask(snap, reset, existing.RunnerID, existing.Sync, now, true)
			}
			reset.UpdatedAt = now
			updated, err := tx.UpdateTask(ctx, reset)
			if err != nil {
				return err
			}
			out.Task, out.Schedules, out.Triggers = updated, before.Schedules, before.Triggers
			if concurrencyChanged(existing, updated) {
				if err := tx.RewindQueuedByRunner(ctx, existing.RunnerID, now); err != nil {
					return fmt.Errorf("rewind queued: %w", err)
				}
				wakeChange = true
			}
			moved, err := shortenJitter(ctx, tx, existing, updated, now)
			if err != nil {
				return err
			}
			wakeChange = wakeChange || moved
			if haveSnap && hasOverride(existing, overrideSchedules) && !hasOverride(updated, overrideSchedules) {
				if out.Schedules, schedulesChange, err = replaceSchedules(ctx, tx, taskID, snap.Schedules, true, now); err != nil {
					return err
				}
			}
			changed = changedFields(existing, updated, schedulesChange, false)
			change = newTaskChange(domain.TaskChangeReset, now)
			return recordChange(ctx, tx, change, before, out, changed, nil)
		})
	}); err != nil {
		return TaskWithChildren{}, err
	}
	if schedulesChange {
		s.publishSchedule(ctx, orgID, taskID, len(out.Schedules) > 0)
	} else if wakeChange {
		s.bumpWake(orgID)
	}
	if out.Task.Kind.IsService() {
		s.publishServiceApply(ctx, orgID, out.Task)
	}
	details := map[string]any{}
	if len(fields) > 0 { // none: every field was cleared
		details["fields"] = fields
	}
	if len(changed) > 0 {
		details["changeId"] = change.ID
	}
	s.recordTask(ctx, orgID, "task.clear_overrides", out.Task, details)
	return out, nil
}

// TOMLValues is what each of t's overridden fields is in its runwisp.toml,
// keyed like OverriddenFields and shaped like the task's JSON fields, so the
// dashboard can show the value a reset returns to. Nil for a Station task or
// one no sync has stored a snapshot for. failures is never listed (the TOML's
// list stays on the daemon), nor is script (the dashboard previews the
// resolved script already). warnAfter only when the sync carried one: older
// daemons have the setting but don't report it.
func TOMLValues(t domain.Task) map[string]any {
	snap, ok := tomlSnapshot(t)
	if !ok || len(t.OverriddenFields) == 0 {
		return nil
	}
	base := tomlBase(t, snap)
	out := make(map[string]any, len(t.OverriddenFields))
	for _, key := range t.OverriddenFields {
		switch key {
		case overrideFailures, overrideScript:
		case overrideWarnAfter:
			if base.WarnAfter != nil {
				out[key] = base.WarnAfter
			}
		case overrideSchedules:
			rows := make([]map[string]any, len(snap.Schedules))
			for i, s := range snap.Schedules {
				row := newScheduleRow("", s, false, time.Time{})
				rows[i] = map[string]any{"cron": row.Cron, "timezone": row.Timezone, "enabled": row.Enabled}
			}
			out[key] = rows
		case overrideEnv: // the TOML's secrets stay on the daemon
			out[key] = emptyMapNil(base.Env)
		default:
			if get, ok := overrideFields[key]; ok {
				out[key] = get(base)
			}
		}
	}
	return out
}
