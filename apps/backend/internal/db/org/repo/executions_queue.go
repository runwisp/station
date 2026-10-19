package orgrepo

import (
	"context"
	"time"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
)

// IncrementDispatchAttempts bumps dispatch_attempts and resets dispatch_after
// to the new value. Used by the offline-runner backoff path.
func (r *Repo) IncrementDispatchAttempts(ctx context.Context, id string, dispatchAfter, updatedAt time.Time) error {
	dispatchMs := timeToEpochMS(dispatchAfter)
	return r.q.IncrementDispatchAttempts(ctx, orgsqlc.IncrementDispatchAttemptsParams{
		OrgID:         r.orgID,
		DispatchAfter: &dispatchMs,
		UpdatedAt:     timeToEpochMS(updatedAt),
		ID:            id,
	})
}

// DeferQueuePending pushes dispatch_after out without touching
// dispatch_attempts. Used by the concurrency queue-backoff path: a run waiting
// behind a long-running sibling must not accrue attempts toward the reap
// threshold, which is reserved for genuine offline-runner deferrals. The
// first deferral also stamps queued_at = now.
func (r *Repo) DeferQueuePending(ctx context.Context, id string, dispatchAfter, now time.Time) error {
	dispatchMs := timeToEpochMS(dispatchAfter)
	return r.q.DeferQueuePending(ctx, orgsqlc.DeferQueuePendingParams{
		OrgID:         r.orgID,
		DispatchAfter: &dispatchMs,
		Now:           timeToEpochMS(now),
		ID:            id,
	})
}

// RewindQueuedByRunner makes runnerID's slot-waiting (queued_at set) pending
// executions due at now. Called when a concurrency slot on the runner frees.
func (r *Repo) RewindQueuedByRunner(ctx context.Context, runnerID string, now time.Time) error {
	nowMs := timeToEpochMS(now)
	return r.q.RewindQueuedByRunner(ctx, orgsqlc.RewindQueuedByRunnerParams{
		OrgID:    r.orgID,
		Now:      &nowMs,
		RunnerID: runnerID,
	})
}

// AdoptExecutionsByFingerprint re-binds runnerID's active executions whose
// daemon fingerprint is fingerprint to connectionID, returning how many moved.
// Called when a daemon reconnects, so its runs follow it to the new socket.
func (r *Repo) AdoptExecutionsByFingerprint(ctx context.Context, runnerID, fingerprint, connectionID string, now time.Time) (int64, error) {
	return r.q.AdoptExecutionsByFingerprint(ctx, orgsqlc.AdoptExecutionsByFingerprintParams{
		OrgID:        r.orgID,
		RunnerID:     runnerID,
		Fingerprint:  &fingerprint,
		ConnectionID: &connectionID,
		UpdatedAt:    timeToEpochMS(now),
	})
}

// ResetPendingDispatchAfter rewinds dispatch_after to `now`, and the offline
// attempts to zero, for every pending execution of runnerID whose offline
// backoff pushed it into the future. Rows in retry backoff are left alone.
// Called on runner reconnect so the deferred backlog dispatches on the next
// worker pass instead of waiting out the backoff ladder.
func (r *Repo) ResetPendingDispatchAfter(ctx context.Context, runnerID string, now time.Time) error {
	nowMs := timeToEpochMS(now)
	return r.q.ResetPendingDispatchAfter(ctx, orgsqlc.ResetPendingDispatchAfterParams{
		OrgID:         r.orgID,
		DispatchAfter: &nowMs,
		UpdatedAt:     nowMs,
		RunnerID:      runnerID,
	})
}

// DeferOfflinePendingByRunner bulk-defers one runner's entire due pending
// backlog in a single UPDATE: each row's dispatch_attempts is incremented and
// its dispatch_after recomputed by the SQL CASE ladder that mirrors
// offlinebackoff.Schedule. Rows already at/above maxAttempts are left for the
// per-row reap path. Returns the number of rows deferred (the backlog size),
// used for the worker's per-cycle summary log and dispatch metric. Mirrors
// ResetPendingDispatchAfter's epoch-ms conversion.
func (r *Repo) DeferOfflinePendingByRunner(ctx context.Context, runnerID string, now time.Time, maxAttempts int) (int64, error) {
	return r.q.DeferOfflinePendingByRunner(ctx, orgsqlc.DeferOfflinePendingByRunnerParams{
		OrgID:       r.orgID,
		Now:         timeToEpochMS(now),
		RunnerID:    runnerID,
		MaxAttempts: int64(maxAttempts),
	})
}
