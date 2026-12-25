// Package worker is the wake-index claim loop. It claims due orgs through the
// wake index's Claim, which grants a short lease instead of removing the org
// from the index, and processes up to claimMax of them concurrently. A
// cycle that exits without parking its org loses nothing: the org resurfaces
// at lease expiry.
// The worker keeps no per-org state between cycles except, in memory, when it
// first processed each org (see memstate.FirstCycles).
package worker

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"runtime/pprof"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/dispatch"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/timeouts"
)

// MaxDueSchedulesPerCycle bounds the cron evaluation per processOrg pass.
// MaxPendingsPerCycle bounds dispatch evaluation; MaxExpiredPerCycle the
// timeout-reaper. They keep one pass's work bounded however large an org's
// backlog grows.
const (
	MaxDueSchedulesPerCycle = 64
	MaxPendingsPerCycle     = 256
	MaxExpiredPerCycle      = 256
)

// SoftDeleteGrace is how long a soft-deleted execution (retention-evicted or
// user-trashed: one unified trash) stays restorable before purge
// hard-deletes it and its log archive. A task its runner's runwisp.toml
// dropped stays in the trash just as long.
//
// Read by both purge and its wake candidate (nextWake); if it
// ever becomes configurable, both sites must read the same value.
const SoftDeleteGrace = 7 * 24 * time.Hour

// FarFutureWake parks an org with no deadline at all: an idle org costs no
// DB reads until an event bumps it. That holds only while every time-based
// duty of processOrg is a wake candidate in nextWake (schedules, pending
// dispatch_after, run/ack deadlines, run alerts, trash purge, check-in deadlines) and every state change that
// creates one bumps the wake (enqueue, schedule/task/runner edits, runner
// connect/disconnect, terminal reports, bulk trash). A new periodic duty must
// add its own candidate rather than rely on a periodic idle pass.
//
// 100y in epoch-ms stays far below 2^53, so the score is exact even as a
// float64.
const FarFutureWake = 100 * 365 * 24 * time.Hour

// MinRewake is how soon an org whose next deadline has already passed is
// re-parked. Without it, an org left with a past-due candidate after a full pass (a row that errors on
// every attempt, a >MaxPendingsPerCycle backlog tail) parks "due now" and the
// drain loop reclaims it instantly - a hot spin. One second converts that
// pathology into a 1Hz retry while barely delaying genuine backlog tails.
const MinRewake = time.Second

// WakeRetry is the short park applied on a transient failure - either a whole
// processOrg cycle that errored, or a nextWake candidate query that errored.
// It pulls the org back to the race in seconds instead of letting it drift to
// the FarFutureWake idle horizon (the seeder's add-if-missing won't pull an
// over-parked org back, so a dropped candidate would wait for the next event).
const WakeRetry = 30 * time.Second

// HeldSlotRewake caps the park of an org whose concurrency slots are held. The
// counters' leak-backstop TTL (2h, memstate's concCounterTTL) is refreshed
// only by claims, releases and the per-cycle sync, so a run outliving it with no
// deadline of its own would let the counter expire and the limit over-admit.
// Must stay below that TTL.
const HeldSlotRewake = time.Hour

// Worker is the wake-index claim loop.
type Worker struct {
	archives         logobject.ArchiveDeleter
	wake             *memstate.WakeIndex
	concurrency      *memstate.ConcurrencyChecker
	publisher        core.EventPublisher
	repos            RepoFactory
	dispatcher       *dispatch.Dispatcher
	terminalizer     *terminalize.Terminalizer
	cron             *cron.Evaluator
	clock            timex.Clock
	logger           *slog.Logger
	metrics          *metrics.Registry
	sleepIdle        time.Duration
	claimMax         int
	maxAckRedispatch int
	disconnectGrace  time.Duration
	sweepUnseen      func(ctx context.Context, orgID string, firstCycle time.Time) error
	purgeOrg         func(ctx context.Context, orgID string) (bool, error)
	logIndexCheck    func(orgID string)
	firstCycles      *memstate.FirstCycles
	downtime         func(now time.Time) (from, until time.Time)
	// nudgeCh interrupts the idle sleep when an event (enqueue insert, runner
	// connect, terminal slot release) made an org due NOW. Buffered cap 1: a
	// nudge while one is pending coalesces. The wake index stays the source of
	// truth; sleepIdle remains the backstop for bumps that come without a
	// nudge.
	nudgeCh chan struct{}
}

// New builds a Worker.
func New(d Deps) *Worker {
	logger := cmp.Or(d.Logger, slog.Default())
	if d.SleepIdle <= 0 {
		d.SleepIdle = 5 * time.Second
	}
	if d.ClaimMax <= 0 {
		d.ClaimMax = 1
	}
	if d.MaxAckRedispatch <= 0 {
		d.MaxAckRedispatch = timeouts.MaxAckRedispatch
	}
	if d.FirstCycles == nil {
		d.FirstCycles = memstate.NewFirstCycles()
	}
	term := d.Terminalizer
	if term == nil {
		term = terminalize.New(terminalize.Deps{
			Concurrency: d.Concurrency,
			Publisher:   d.Publisher,
			Clock:       d.Clock,
			Logger:      logger,
			Metrics:     d.Metrics,
		})
	}
	if d.Archives == nil {
		d.Archives = logobject.Archives{}
	}
	if d.LogIndexCheck == nil {
		d.LogIndexCheck = func(string) {}
	}
	return &Worker{
		archives:         d.Archives,
		wake:             d.Wake,
		concurrency:      d.Concurrency,
		publisher:        d.Publisher,
		repos:            d.Repos,
		dispatcher:       d.Dispatcher,
		terminalizer:     term,
		cron:             d.Cron,
		clock:            d.Clock,
		logger:           logger,
		metrics:          d.Metrics,
		sleepIdle:        d.SleepIdle,
		claimMax:         d.ClaimMax,
		maxAckRedispatch: d.MaxAckRedispatch,
		disconnectGrace:  d.DisconnectGrace,
		sweepUnseen:      d.SweepUnseenConnections,
		purgeOrg:         d.PurgeOrg,
		logIndexCheck:    d.LogIndexCheck,
		firstCycles:      d.FirstCycles,
		downtime:         d.Downtime,
		nudgeCh:          make(chan struct{}, 1),
	}
}

// Nudge wakes the loop out of its idle sleep so a just-bumped org is claimed
// immediately instead of waiting out sleepIdle. Non-blocking: if a nudge is
// already pending the new one coalesces. Safe from any goroutine.
func (w *Worker) Nudge() {
	select {
	case w.nudgeCh <- struct{}{}:
	default:
	}
}

// Run drives the loop until ctx is cancelled. Runtime errors per cycle are
// logged and retried; only ctx-cancel exits.
func (w *Worker) Run(ctx context.Context) error {
	w.logger.Info("worker started", "claimMax", w.claimMax, "sleepIdle", w.sleepIdle)
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		// Drain: a tick that claimed work is followed immediately by another
		// claim: sleepIdle is only slept when nothing was due. Sleeping
		// unconditionally turned claimMax into a throughput ceiling
		// (claimMax orgs per sleepIdle): a backlog of N due orgs, e.g. a
		// thundering herd of idle-horizon rewakes landing together: delayed
		// a fresh enqueue's dispatch by up to N*sleepIdle/claimMax (observed
		// live: ~3 minutes from insert to dispatch).
		if w.tick(ctx) > 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-w.nudgeCh:
		case <-w.clock.After(w.idleFor()):
		}
	}
}

// idleFor is how long to sleep with nothing due: until the next org's wake, so
// a schedule fires on its second, and at most sleepIdle.
func (w *Worker) idleFor() time.Duration {
	next, ok := w.wake.Next()
	if !ok {
		return w.sleepIdle
	}
	return max(min(time.UnixMilli(next).Sub(w.clock.Now()), w.sleepIdle), 0)
}

// tick claims up to claimMax due orgs and processes them, returning how many
// it claimed so Run can keep draining a backlog without sleeping.
//
// Claim moves the orgs' scores to a lease horizon (not out of the wake
// index), so a cycle abandoned anywhere in this function forfeits the orgs
// back to the index at lease expiry. Park CAS-releases the lease: it only writes nextWake
// if the score is still our lease value, so a Bump that landed mid-cycle
// (fresh enqueue, runner reconnect) survives and the org is reclaimed
// immediately by the next tick instead of being parked over.
//
// Claimed orgs are processed concurrently (one goroutine each, all sharing
// the single leaseExpiry) so a slow org cannot head-of-line-block the rest
// of the batch (and push the batch past its lease). claimMax bounds the
// fan-out. Each processOrg opens its own org DB and builds its own repo
// bundle (orgrepos.Factory.Open shares no mutable state), and the injected
// store and bus clients are goroutine-safe, so the goroutines touch no shared
// mutable state. Per-org errors stay contained to their own goroutine, as
// before.
func (w *Worker) tick(ctx context.Context) int {
	now := w.clock.Now()
	ids, leaseExpiry := w.wake.Claim(now.UnixMilli(), w.claimMax)
	var g errgroup.Group
	for _, orgID := range ids {
		g.Go(func() error {
			// Labelled so a CPU profile can be split by org.
			pprof.Do(ctx, pprof.Labels("org", orgID), func(ctx context.Context) {
				w.processAndPark(ctx, orgID, leaseExpiry)
			})
			return nil
		})
	}
	_ = g.Wait() // goroutines never return an error; errors are logged per-org.
	return len(ids)
}

// processAndPark runs one org's cycle and re-parks its wake against the shared
// lease. Split out of tick so each claimed org runs in its own goroutine.
func (w *Worker) processAndPark(ctx context.Context, orgID string, leaseExpiry int64) {
	if w.purgeOrg != nil && w.purgeAndPark(ctx, orgID, leaseExpiry) {
		return
	}
	nextWake, err := w.processOrg(ctx, orgID)
	if err != nil {
		w.logger.Error("worker: processOrg", "orgId", orgID, "err", err)
		nextWake = w.clock.Now().Add(WakeRetry)
	}
	w.park(orgID, leaseExpiry, nextWake)
}

// purgeSlice bounds one claim's share of an org's purge. A big org's purge
// (every row, every stored object) can take minutes, and the worker runs
// other orgs' cycles only between claims. Each purge step can run again, so
// a slice that runs out re-parks the org now, behind the orgs already due,
// and the next claim carries on.
var purgeSlice = 10 * time.Second

// purgeAndPark runs the purge hook for a claimed org, reporting false when the
// org isn't being deleted. A purged org leaves the wake index and this
// process's memory; a failed purge is retried after WakeRetry.
func (w *Worker) purgeAndPark(ctx context.Context, orgID string, leaseExpiry int64) bool {
	slice, cancel := context.WithTimeout(ctx, purgeSlice)
	purged, err := w.purgeOrg(slice, orgID)
	sliceOver := slice.Err() != nil && ctx.Err() == nil
	cancel()
	if !purged {
		return false
	}
	if err != nil && sliceOver {
		w.logger.Info("worker: purge of deleted org continues next claim", "orgId", orgID)
		w.park(orgID, leaseExpiry, w.clock.Now())
		return true
	}
	if err != nil {
		w.logger.Error("worker: purge deleted org", "orgId", orgID, "err", err)
		w.park(orgID, leaseExpiry, w.clock.Now().Add(WakeRetry))
		return true
	}
	w.wake.Remove(orgID)
	w.firstCycles.Forget(orgID)
	return true
}

func (w *Worker) park(orgID string, leaseExpiry int64, nextWake time.Time) {
	w.wake.Park(orgID, leaseExpiry, nextWake.UnixMilli())
}

func (w *Worker) processOrg(ctx context.Context, orgID string) (time.Time, error) {
	bundle, closeFn, err := w.repos.Open(ctx, orgID)
	if err != nil {
		return time.Time{}, fmt.Errorf("open org db: %w", err)
	}
	defer closeFn()

	now := w.clock.Now()

	// Until reconcileAt (first cycle + disconnect grace), a lapsed deadline
	// may only mean a daemon has not reconnected yet: the reconcile steps wait, and
	// nextWake parks the org at reconcileAt. The first cycle past it reconciles
	// the connections this process never saw, before anything else, so the
	// retries of the runs it crashes dispatch in this same cycle.
	firstCycle, reconcileAt, sweep := w.firstCycles.Begin(orgID, now, w.disconnectGrace)
	sweepFailed := false
	if sweep && w.sweepUnseen != nil {
		if err := w.sweepUnseen(ctx, orgID, firstCycle); err != nil {
			w.logger.Error("worker: unseen connections", "orgId", orgID, "err", err)
			w.firstCycles.Retry(orgID)
			sweepFailed = true
		}
	}

	// Seed the first fire time for freshly-created schedules. Newly inserted
	// rows carry a NULL next_run_at; without this they would never become
	// "due". Seeding (vs. firing) keeps standard cron semantics: a task is
	// not run at creation, only at its next matching instant.
	moreToSeed, err := w.seedNewSchedules(ctx, orgID, bundle, now)
	if err != nil {
		w.logger.Error("worker: seed schedules", "orgId", orgID, "err", err)
	}

	// Cron: insert pending rows for due schedules.
	if err := w.fireDueSchedules(ctx, orgID, bundle, now); err != nil {
		w.logger.Error("worker: fire schedules", "orgId", orgID, "err", err)
	}

	// Reconcile concurrency counters down to DB truth BEFORE admission
	// decisions: a slot leaked by a missed release (a bug or an early return)
	// is repaired here, so a concurrencyLimit=1 task blocked by a phantom claim
	// dispatches this cycle instead of waiting out the counter TTL. Running this before our
	// own TryClaims also means the recount can never stomp them.
	held, err := w.syncConcurrency(ctx, orgID, bundle)
	if err != nil {
		w.logger.Warn("worker: concurrency sync", "orgId", orgID, "err", err)
	}

	// Dispatch decisions for pendings whose dispatch_after has passed.
	if err := w.dispatchPendings(ctx, orgID, bundle, now); err != nil {
		w.logger.Error("worker: dispatch", "orgId", orgID, "err", err)
	}

	if !now.Before(reconcileAt) {
		// Ack reconciliation: re-publish or terminalize dispatched/stopping
		// rows whose ack/stop deadline has lapsed.
		if err := w.reconcileUnconfirmed(ctx, orgID, bundle, now); err != nil {
			w.logger.Error("worker: ack sweep", "orgId", orgID, "err", err)
		}

		// Timeout reconciliation: flip dispatched/running rows whose overall
		// deadline has passed.
		if err := w.reapExpired(ctx, orgID, bundle, now); err != nil {
			w.logger.Error("worker: reap", "orgId", orgID, "err", err)
		}

		// Alerts for runs that haven't started, or are still going. After the
		// grace too: a runner still reconnecting starts what waits for it.
		if err := w.raiseDueAlerts(ctx, orgID, bundle, now); err != nil {
			w.logger.Error("worker: run alerts", "orgId", orgID, "err", err)
		}
	}

	// Check-in machines whose ping didn't come in time.
	if err := w.missCheckIns(ctx, orgID, bundle, now); err != nil {
		w.logger.Error("worker: check-ins", "orgId", orgID, "err", err)
	}

	// Purge soft-deleted rows past their 7-day grace (retention-evicted
	// or user-trashed alike) and their log archives. nextWake parks the
	// org at the oldest trashed row's deadline.
	runsLeft := w.purge(ctx, orgID, "runs", now, bundle.Executions.ListExpiredSoftDeleted, bundle.Executions.HardDeleteExecutionsByIDs)
	tasksLeft := w.purge(ctx, orgID, "tasks", now, bundle.Tasks.ListExpiredTrashedTasks, bundle.Tasks.HardDeleteTrashedTasks)

	// Compute the next wake. Held slots cap it at HeldSlotRewake so the next
	// sync refreshes their counters' TTL before it lapses.
	wake := w.nextWake(ctx, bundle, now, reconcileAt, runsLeft || tasksLeft)
	if retry := now.Add(WakeRetry); sweepFailed && wake.After(retry) {
		wake = retry
	}
	if limit := now.Add(HeldSlotRewake); held && wake.After(limit) {
		wake = limit
	}
	if limit := now.Add(MinRewake); moreToSeed && wake.After(limit) {
		wake = limit
	}
	return wake, nil
}
