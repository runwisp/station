package taskmgmt

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// SyncTaskInput is one task in a SyncRunnerTasksInput snapshot. The daemon
// produces these from its TOML config; the station reconciles by (runnerID,
// name).
type SyncTaskInput struct {
	Name        string
	Group       string
	Description string
	// ComposeService is the compose service a [compose.<alias>] block imported
	// the task from; empty for any other task.
	ComposeService      string
	Distribution        domain.Distribution
	ConcurrencyLimit    *int
	ConcurrencyBehavior domain.ConcurrencyBehavior
	MaxQueueSize        *int
	RestartPolicy       domain.RestartPolicy
	RetryDelay          *int
	RetryBackoff        *domain.RetryBackoff
	MaxRetries          *int
	Timeout             *int
	Env                 map[string]string
	// SecretNames are the names of the task's runwisp.toml secrets; their
	// values never leave the runner.
	SecretNames     []string `json:",omitempty"`
	GracefulStop    *int
	LogMaxSize      *int64
	LogOnFull       string
	Priority        *int
	Script          json.RawMessage
	InputDefinition domain.InputDefinition
	InputValues     domain.InputValues
	Enabled         *bool
	// ManualTrigger false: runwisp.toml's manual_trigger = false; no run
	// started by hand and no service control. nil = true.
	ManualTrigger *bool
	Schedules     []ScheduleInput
	// Service-only fields. Kind=="service" marks a daemon-supervised service the
	// daemon syncs up from its TOML [services.*]/[compose.*]. The rest are its
	// restart/instance knobs (milliseconds for the durations). Nil/empty means
	// the field is unset (daemon default).
	Kind              domain.TaskKind
	Instances         *int
	Autostart         *bool
	RestartDelay      *int
	RestartBackoff    *domain.ServiceRestartBackoff
	BackoffResetAfter *int
	// Scheduler knobs from the daemon's TOML (add-only on the wire): CatchUp
	// empty and Jitter/MaxCatchUpRuns nil mean "not sent" (an older daemon, or
	// the key is unset), in which case the stored value is left untouched.
	CatchUp        domain.MissedRunPolicy
	MaxCatchUpRuns *int
	Jitter         *int // milliseconds
}

// maxSyncIDBytes bounds a sync id: daemons send a 16-hex-digit catalog
// hash. maxOrgTasks bounds an org's task rows, trashed ones included:
// twice the 10k tasks one sync may carry. It also bounds the task list,
// which returns them all.
const (
	maxSyncIDBytes = 128
	maxOrgTasks    = 20_000
)

// syncIngestVersion is folded into the catalog hash a sync records. Bump it
// whenever sync ingestion learns something new (a task kind, a catalog field
// it used to drop): every runner's recorded hash then stops matching, so each
// daemon sends one full sync after the upgrade and its catalog lands with
// what this station now understands. 3: station-declared services left the
// catalog (hello reports them).
const syncIngestVersion = 3

// knownTasksHash is the form a daemon's catalog hash is recorded in.
func knownTasksHash(hash string) string {
	return fmt.Sprintf("%d:%s", syncIngestVersion, hash)
}

// TasksHashKnown reports whether hash names the task catalog the runner last
// synced, so its daemon can skip sending it again. Any doubt says no: a sync
// is always safe.
func (s *Service) TasksHashKnown(ctx context.Context, orgID, runnerID, hash string) (bool, error) {
	if hash == "" {
		return false, nil
	}
	var stored string
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		var err error
		stored, err = repo.GetRunnerTasksHash(ctx, runnerID)
		return err
	})
	return err == nil && stored == knownTasksHash(hash), err
}

// SyncRunnerTasksInput is the full snapshot the daemon sends (tasks:sync)
// when the station doesn't know its catalog and on TOML reload. SyncID is the
// catalog's hash. Any task previously synced for this runner that is not in
// this snapshot (and not matched as a rename) goes to the trash: hidden,
// revived if a later snapshot names it again, purged after the trash grace.
type SyncRunnerTasksInput struct {
	Tasks  []SyncTaskInput
	SyncID string
	// LeftOut names catalog tasks the caller couldn't read; like a task
	// this sync can't take, each keeps its existing row as it is.
	LeftOut []string
}

// SyncSummary is the response payload, in the summary shape the runner-side
// decoder expects. MarkedOutOfSync counts the tasks this sync trashed; the
// name is the daemon's wire field.
type SyncSummary struct {
	Added           int
	Updated         int
	MarkedOutOfSync int
	Total           int
}

// SyncRunnerTasks reconciles the runner's TOML snapshot with the station DB.
//
// It upserts each incoming task by (orgId, runnerId, name), falling back to a
// rename match (matchRenames), replaces schedules in the same transaction,
// revives trashed tasks the snapshot names again and trashes the TOML tasks
// it no longer names. The provided syncId is stored on every task touched in
// this call for debuggability.
//
// The steps live in their own files: prepareSnapshot (sync_validate.go)
// checks the request, applySync (sync_apply.go) writes it in one
// transaction, and publishSyncResult tells the other modules afterwards.
func (s *Service) SyncRunnerTasks(ctx context.Context, orgID, runnerID string, in SyncRunnerTasksInput) (SyncSummary, error) {
	snap, err := s.prepareSnapshot(orgID, runnerID, in)
	if err != nil {
		return SyncSummary{}, err
	}
	now := s.clock.Now().UTC()
	syncID := ptr.NilIfZero(snap.syncID)

	var res syncResult
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			var err error
			res, err = applySync(ctx, tx, runnerID, snap, syncID, now)
			return err
		})
	}); err != nil {
		return SyncSummary{}, err
	}
	s.publishSyncResult(ctx, orgID, runnerID, res)
	return res.summary, nil
}

// publishSyncResult publishes what a committed sync changed: schedule
// events for the scheduler, a wake for newly trashed tasks, rename audit
// entries, and the removal of station declarations a TOML service adopted.
func (s *Service) publishSyncResult(ctx context.Context, orgID, runnerID string, res syncResult) {
	for _, ev := range res.schedules {
		subj := msg.TopicScheduleUpsert(orgID)
		if !ev.hasNow {
			subj = msg.TopicScheduleDelete(orgID)
		}
		s.publishSchedule(ctx, subj, msg.ScheduleEvent{OrgID: orgID, TaskID: ev.taskID})
	}
	// The trash purge is a wake deadline of the org (deleted_at + grace), and an
	// idle org may be parked indefinitely: wake it so its next park includes the
	// new deadline.
	if res.summary.MarkedOutOfSync > 0 {
		s.bumpWake(ctx, orgID)
	}
	for _, r := range res.renamed {
		s.recordTask(ctx, orgID, "task.rename", r.task, map[string]any{"from": r.from, "source": "toml"})
	}
	// Its daemons still run the old declaration (station-<id>) next to the
	// adopted service: remove it.
	for _, id := range res.adopted {
		s.publishServiceControl(ctx, orgID, runnerID, domain.ServiceRef{TaskID: id}, "remove")
	}
}
