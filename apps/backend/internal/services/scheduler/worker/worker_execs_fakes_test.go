package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/retention"
)

type memExecs struct {
	rows          map[string]domain.Execution
	pendingDue    []domain.Execution
	queued        []domain.Execution // pending, waiting out QueueFallback (not due)
	expired       []domain.Execution
	ackExpired    []domain.Execution
	alertsDue     []domain.Execution // ClaimDueAlerts, returned once
	dispatched    []string
	redispatched  []string
	terminal      []string
	terminalKinds map[string]domain.ExecutionStatus
	events        []domain.ExecutionEvent
	skipped       []string
	incremented   []string
	deferredQueue []string
	insertedNew   []domain.Execution
	idemKeys      map[string]bool
	pendingCount  int
	oldestPending domain.Execution
	resetRunners  []string
	deferCalls    []string // runner IDs passed to DeferOfflinePendingByRunner
	purgeCalled   int
	purgedPaths   []string
	purgeTotal    int // rows deleted; defaults to len(purgedPaths) when unset
	purgeErr      error
	hardDeleted   []string
	trashedAt     *time.Time     // WakeCandidates.OldestDeletedAt
	ackDeadline   *time.Time     // WakeCandidates.AckDeadline
	alertAt       *time.Time     // WakeCandidates.AlertAt
	activeRunners map[string]int // ActiveConcurrencyCounts (runner side)
}

func (m *memExecs) MarkExecutionDispatched(_ context.Context, id, _ string, _ *string, _ *time.Time, _ time.Time, _ *string, _ json.RawMessage, _ time.Time) (int64, error) {
	m.dispatched = append(m.dispatched, id)
	return 1, nil
}

func (m *memExecs) MarkExecutionRedispatched(_ context.Context, id, _ string, _ *string, _ time.Time, _ time.Time) (int64, error) {
	m.redispatched = append(m.redispatched, id)
	return 1, nil
}

func (m *memExecs) MarkExecutionTerminalIfActive(_ context.Context, id string, status domain.ExecutionStatus, _ *time.Time, _ *int, _ *domain.EndReason, _ *string, _ *int64, _ domain.TerminalReport, _ time.Time) (int64, error) {
	m.terminal = append(m.terminal, id)
	if m.terminalKinds == nil {
		m.terminalKinds = map[string]domain.ExecutionStatus{}
	}
	m.terminalKinds[id] = status
	return 1, nil
}

func (m *memExecs) InsertExecutionEvent(_ context.Context, ev domain.ExecutionEvent) error {
	m.events = append(m.events, ev)
	return nil
}

func (m *memExecs) MarkPendingTerminal(_ context.Context, id string, _ domain.ExecutionStatus, _ domain.EndReason, _, _ time.Time) (int64, error) {
	m.skipped = append(m.skipped, id)
	return 1, nil
}

func (m *memExecs) IncrementDispatchAttempts(_ context.Context, id string, _ time.Time, _ time.Time) error {
	m.incremented = append(m.incremented, id)
	return nil
}

func (m *memExecs) DeferQueuePending(_ context.Context, id string, _ time.Time, _ time.Time) error {
	m.deferredQueue = append(m.deferredQueue, id)
	return nil
}

func (m *memExecs) MarkExecutionStopping(context.Context, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

func (m *memExecs) TerminateCandidateByRunnerTask(context.Context, string, string) (domain.Execution, error) {
	return domain.Execution{}, core.ErrNotFound
}

// RewindQueuedByRunner makes the runner's slot-waiting rows (queued) due by
// moving them onto pendingDue, as the real UPDATE does via dispatch_after.
func (m *memExecs) RewindQueuedByRunner(_ context.Context, runnerID string, _ time.Time) error {
	kept := m.queued[:0]
	for _, e := range m.queued {
		if e.RunnerID == runnerID {
			m.pendingDue = append(m.pendingDue, e)
		} else {
			kept = append(kept, e)
		}
	}
	m.queued = kept
	return nil
}

func (m *memExecs) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	if e, ok := m.rows[id]; ok {
		return e, nil
	}
	return domain.Execution{}, core.ErrNotFound
}

// InsertExecutionPending emulates the (task_id, idempotency_key) unique
// index: a duplicate key reports core.ErrConflict exactly like the repo's
// mapConflict path.
func (m *memExecs) InsertServiceExecution(context.Context, domain.Execution) (bool, error) {
	return false, nil
}

func (m *memExecs) InsertExecutionPending(_ context.Context, exec domain.Execution) (domain.Execution, error) {
	if exec.IdempotencyKey != nil {
		k := exec.TaskID + "\x00" + *exec.IdempotencyKey
		if m.idemKeys == nil {
			m.idemKeys = map[string]bool{}
		}
		if m.idemKeys[k] {
			return domain.Execution{}, core.ErrConflict
		}
		m.idemKeys[k] = true
	}
	m.insertedNew = append(m.insertedNew, exec)
	if m.rows == nil {
		m.rows = map[string]domain.Execution{}
	}
	m.rows[exec.ID] = exec
	return exec, nil
}

func (m *memExecs) ListPendingDue(_ context.Context, _ time.Time, limit int) ([]domain.Execution, error) {
	// Honor the limit like the real query so a >MaxPendingsPerCycle backlog
	// test can prove the bulk defer covers rows beyond the listed window.
	if limit > 0 && limit < len(m.pendingDue) {
		return m.pendingDue[:limit], nil
	}
	return m.pendingDue, nil
}

func (m *memExecs) ListRunningExpired(context.Context, time.Time, int) ([]domain.Execution, error) {
	return m.expired, nil
}

func (m *memExecs) ListAckExpired(context.Context, time.Time, int) ([]domain.Execution, error) {
	return m.ackExpired, nil
}

func (m *memExecs) ClaimDueAlerts(context.Context, time.Time, int) ([]domain.Execution, error) {
	due := m.alertsDue
	m.alertsDue = nil
	return due, nil
}

func (m *memExecs) ListActiveByConnection(context.Context, string, string, int) ([]domain.Execution, error) {
	return nil, nil
}

func (m *memExecs) FindPendingRetryChild(context.Context, string) (domain.Execution, error) {
	return domain.Execution{}, core.ErrNotFound
}

func (m *memExecs) ResumeLostExecution(context.Context, string, string, string, time.Time) (int64, error) {
	return 0, nil
}

func (m *memExecs) WakeCandidates(context.Context) (domain.WakeCandidates, error) {
	return domain.WakeCandidates{OldestDeletedAt: m.trashedAt, AckDeadline: m.ackDeadline, AlertAt: m.alertAt}, nil
}

func (m *memExecs) QueueCounts(context.Context, string, string) (domain.QueueCounts, error) {
	return domain.QueueCounts{Waiting: m.pendingCount}, nil
}

func (m *memExecs) OldestPendingByRunnerTask(context.Context, string, string) (domain.Execution, error) {
	if m.oldestPending.ID == "" {
		return domain.Execution{}, core.ErrNotFound
	}
	return m.oldestPending, nil
}

func (m *memExecs) AdoptExecutionsByFingerprint(context.Context, string, string, string, time.Time) (int64, error) {
	return 0, nil
}

func (m *memExecs) ResetPendingDispatchAfter(_ context.Context, runnerID string, _ time.Time) error {
	m.resetRunners = append(m.resetRunners, runnerID)
	return nil
}

// DeferOfflinePendingByRunner records the runner and returns the count of
// pendingDue rows it would defer (matching runner, pending, below maxAttempts):
// the same set the real bulk UPDATE touches.
func (m *memExecs) DeferOfflinePendingByRunner(_ context.Context, runnerID string, _ time.Time, maxAttempts int) (int64, error) {
	m.deferCalls = append(m.deferCalls, runnerID)
	var n int64
	for _, e := range m.pendingDue {
		if e.RunnerID == runnerID && e.Status == domain.ExecutionStatusPending && e.DispatchAttempts < maxAttempts {
			n++
		}
	}
	return n, nil
}

func (m *memExecs) ActiveConcurrencyCounts(context.Context) (map[string]int, map[string]int, error) {
	return m.activeRunners, nil, nil
}

func (m *memExecs) ListExpiredSoftDeleted(context.Context, int64, int) ([]string, []string, error) {
	m.purgeCalled++
	total := m.purgeTotal
	if total == 0 {
		total = len(m.purgedPaths)
	}
	ids := make([]string, total)
	for i := range ids {
		ids[i] = fmt.Sprintf("x%d", i)
	}
	return ids, m.purgedPaths, m.purgeErr
}

func (m *memExecs) HardDeleteExecutionsByIDs(_ context.Context, ids []string, _ int64) error {
	m.hardDeleted = append(m.hardDeleted, ids...)
	return nil
}

// memInserter is the test stand-in for retention.Inserter: it forwards to
// memExecs.InsertExecutionPending so existing assertions on insertedNew work
// unchanged. Retention itself is exercised in
// internal/services/scheduler/retention.
type memInserter struct{ execs *memExecs }

func (m *memInserter) Insert(ctx context.Context, exec domain.Execution, _ domain.Task) (domain.Execution, error) {
	return m.execs.InsertExecutionPending(ctx, exec)
}

// InsertCapped runs the real queue cap over memExecs, so the cron path's cap
// stays covered here (TestProcessOrg_QueueCapStopsBacklogGrowth).
func (m *memInserter) InsertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, bool, error) {
	return retention.New(m.execs, "org1", 0, nil, func(string, string) bool { return false }, timex.NewFakeAt(time.Time{}), nil).InsertCapped(ctx, exec, task)
}

// SoftDeleteByRetention lets memExecs back a real retention.Inserter; the
// default run count is 0, so it is never called with work to do.
func (m *memExecs) SoftDeleteByRetention(context.Context, string, int, int64, int64) error {
	return nil
}

func (m *memExecs) GetOrgRetention(context.Context) (domain.OrgRetention, error) {
	return domain.OrgRetention{}, nil
}
