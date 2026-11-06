package taskmgmt

import (
	"encoding/json"

	"github.com/runwisp/station-backend/internal/domain"
)

// matchRenames pairs snapshot entries that match no task by name with TOML
// tasks the snapshot no longer names, so a task renamed in runwisp.toml keeps
// its ID, runs, schedules and overrides instead of being re-created while
// the old one goes to the trash. byName (every task of the runner, trashed
// ones included) is re-keyed in place: a paired task is filed under its new
// name, and buildSyncedTask then writes that name.
//
// A pair needs the entry's script to equal the task's last resolved script,
// and the match to be unique: when several tasks carry that script, a task
// the snapshot just dropped beats one already in the trash (a rename split
// across two syncs, the daemon reloading mid-edit); a tie at either level,
// or a task two entries want, pairs nothing. Names match first, so tasks that
// keep their names never pair here, even if they swap scripts. ponytail: a task
// removed while a new one with the same script is added in the same edit reads
// as a rename, and the new task inherits the old one's runs; only a
// user-declared id in runwisp.toml could tell the two apart.
func matchRenames(items []SyncTaskInput, byName map[string]domain.Task) {
	named := make(map[string]struct{}, len(items))
	for _, it := range items {
		named[it.Name] = struct{}{}
	}
	// gone indexes the tasks the snapshot no longer names by script, each
	// decoded once: comparing every entry with every such task was
	// quadratic, and a daemon can send 10k of each.
	gone := make(map[string][]domain.Task)
	for name, t := range byName {
		if _, ok := named[name]; !ok && t.Sync != nil {
			if key, ok := scriptKey(t.ResolvedScript); ok {
				gone[key] = append(gone[key], t)
			}
		}
	}
	if len(gone) == 0 {
		return
	}

	pairs := make(map[string]domain.Task) // new name -> task
	claims := make(map[string]int)        // task ID -> entries wanting it
	for _, it := range items {
		if _, found := byName[it.Name]; found {
			continue
		}
		key, ok := scriptKey(it.Script)
		if !ok {
			continue
		}
		var live, trashed []domain.Task
		for _, t := range gone[key] {
			if t.Trashed() {
				trashed = append(trashed, t)
			} else {
				live = append(live, t)
			}
		}
		pick := live
		if len(pick) == 0 {
			pick = trashed
		}
		if len(pick) == 1 {
			pairs[it.Name] = pick[0]
			claims[pick[0].ID]++
		}
	}
	for newName, t := range pairs {
		if claims[t.ID] != 1 {
			continue
		}
		delete(byName, t.Name)
		byName[newName] = t
	}
}

// sameScript compares two execution defs as JSON values, so key order and
// whitespace don't matter. An empty def matches nothing.
func sameScript(a, b json.RawMessage) bool {
	ka, ok := scriptKey(a)
	if !ok {
		return false
	}
	kb, ok := scriptKey(b)
	return ok && ka == kb
}

// scriptKey is a def's canonical JSON (object keys sorted, whitespace
// dropped), equal for two defs exactly when their values are; false for an
// empty or malformed def.
func scriptKey(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return "", false
	}
	b, err := json.Marshal(v)
	return string(b), err == nil
}
