package core

import (
	"context"
	"errors"
)

// ErrNotFound is the canonical "row missing" sentinel returned by repository
// adapters when they translate the SQL driver's no-rows error. Service code
// errors.Is against this rather than importing database/sql.
var ErrNotFound = errors.New("core: not found")

// ErrConflict is the canonical unique-constraint sentinel. Repository
// adapters translate the driver's UNIQUE-violation error into this so
// service code can treat "row already exists" as an idempotent outcome
// (deterministic cron-fire keys, enqueue redeliveries) without
// string-matching driver messages.
var ErrConflict = errors.New("core: conflict")

// ErrOrgDeleted refuses a request for an organization that was deleted.
var ErrOrgDeleted = errors.New("core: organization deleted")

// ErrRunnerOffline: a request only a connected runner can answer (a log page
// or search over its local log) found none of its daemons connected.
var ErrRunnerOffline = errors.New("core: runner offline")

// ErrManualTriggerOff refuses a run or service control Station would start
// for a task whose runwisp.toml sets manual_trigger = false: its daemon
// refuses them (domain.Task.NoManualTrigger).
var ErrManualTriggerOff = errors.New("core: manual_trigger is off for this task")

// ErrRunDaemonOffline: the runner is connected, but not through the daemon
// that ran the run, which is the one holding its local log.
var ErrRunDaemonOffline = errors.New("core: the daemon that ran this run is offline")

// RequireRunDaemon fails fast, instead of waiting out a reply timeout, when a
// run's local log can't be reached: ErrRunnerOffline when live lists no
// connection for the runner, ErrRunDaemonOffline when the daemon that ran it
// (its recorded connection, or a reconnect with the same fingerprint) isn't
// among them. It returns that daemon as runs records it so the caller can
// address the log command to it; a nil live or runs, or a lookup error, skips
// the matching check.
func RequireRunDaemon(ctx context.Context, live LiveConnectionLister, runs RunDaemonReader, orgID, runnerID, executionID string) (connID, fingerprint string, err error) {
	if runs != nil {
		if c, fp, lerr := runs.RunDaemon(ctx, orgID, executionID); lerr == nil {
			connID, fingerprint = c, fp
		}
	}
	if live == nil {
		return connID, fingerprint, nil
	}
	conns, lerr := live.ListForOrg(ctx, orgID, runnerID)
	if lerr != nil {
		return connID, fingerprint, nil
	}
	if len(conns) == 0 {
		return "", "", ErrRunnerOffline
	}
	if connID == "" {
		return "", "", nil // never dispatched: no daemon holds a log yet
	}
	for _, c := range conns {
		if c.ID == connID || (fingerprint != "" && c.Fingerprint != nil && *c.Fingerprint == fingerprint) {
			return connID, fingerprint, nil
		}
	}
	return "", "", ErrRunDaemonOffline
}

// NotFoundAs is err, or sentinel (a use-case package's own error) when err
// is ErrNotFound.
func NotFoundAs(err, sentinel error) error {
	if errors.Is(err, ErrNotFound) {
		return sentinel
	}
	return err
}
