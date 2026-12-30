package domain

import (
	"encoding/json"
	"time"
)

// TaskChangeAction says how a change to a task's definition was made.
type TaskChangeAction string

const (
	// TaskChangeUpdate is an edit.
	TaskChangeUpdate TaskChangeAction = "update"
	// TaskChangeReset put overridden fields back to their runwisp.toml value.
	TaskChangeReset TaskChangeAction = "reset"
	// TaskChangeRestore brought an earlier version back.
	TaskChangeRestore TaskChangeAction = "restore"
	// TaskChangeAdopt is a runwisp.toml task taking over the Station task of
	// its name.
	TaskChangeAdopt TaskChangeAction = "adopt"
)

// TaskChange is one entry of a task's history: a saved change to its
// definition and the version it replaced. One save on several runners leaves
// one on each copy, all with the same ID (a ULID, so IDs sort by time).
// Who made it is left to the audit log, which is licensed.
type TaskChange struct {
	ID     string
	TaskID string
	At     time.Time
	Action TaskChangeAction
	// Fields are the REST names of the fields it changed.
	Fields []string
	// SecretsSet and SecretsRemoved are names; history never holds a value.
	SecretsSet     []string
	SecretsRemoved []string
	// RestoredFrom is, for a restore, the change whose old version it brought
	// back.
	RestoredFrom string
	// Before is the version the change replaced and After its changed fields'
	// new values, as taskmgmt encodes them. A list leaves both out.
	Before, After json.RawMessage
}
