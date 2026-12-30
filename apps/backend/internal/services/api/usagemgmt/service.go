// Package usagemgmt keeps what daemons measure of CPU and memory use: what each
// task used, which they report on their own (ingest.go stores it, report.go reads
// it), and a run's own history, which is fetched when the run failed or somebody
// opens it (runs.go).
package usagemgmt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/orggate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

var (
	// ErrNotFound: no such runner, task or run in the org.
	ErrNotFound = fmt.Errorf("usagemgmt: %w", core.ErrNotFound)
	// ErrInvalid: a report the daemon should not send again.
	ErrInvalid = errors.New("usagemgmt: invalid report")
)

// Repo is the org data usagemgmt needs.
type Repo interface {
	GetRunnerByID(ctx context.Context, id string) (domain.Runner, error)
	GetExecutionByID(ctx context.Context, id string) (domain.Execution, error)

	RunUsage(ctx context.Context, executionID string) ([]domain.RunUsageChunk, error)
	LastRunUsage(ctx context.Context, executionID string) (domain.RunUsageChunk, error)
	SaveRunUsage(ctx context.Context, executionID string, c domain.RunUsageChunk) error

	UsageRolledUntil(ctx context.Context, runnerID, fingerprint string, until int64) (int64, error)
	SetUsageRolledUntil(ctx context.Context, d domain.UsageDaemon) error
	AddUsageMinutes(ctx context.Context, runnerID, fingerprint string, start int64, data []byte) (bool, error)
	UsageMinutes(ctx context.Context, runnerID, fingerprint string, from, to int64) ([]domain.UsageRow, error)
	UsageTotals(ctx context.Context, runnerID, fingerprint string, bucketHours int, start int64) ([]byte, error)
	SaveUsageTotals(ctx context.Context, fingerprint string, row domain.UsageRow) error
	DeleteOldUsageMinutes(ctx context.Context, before time.Time) error
	StaleUsageDaemons(ctx context.Context, before time.Time) ([]domain.UsageDaemon, error)
	DeleteOldUsageTotals(ctx context.Context, before, beforeMonth time.Time) error

	RunnerIDs(ctx context.Context) ([]string, error)
	ReadUsage(ctx context.Context, f domain.UsageFilter) ([]domain.UsageRow, error)
	LastUsage(ctx context.Context, runnerID string) (row domain.UsageRow, rolledUntil int64, err error)
	UsageTasks(ctx context.Context, ids, runnerIDs, names []string) ([]domain.Task, error)
	ListRunUse(ctx context.Context, f domain.RunUseFilter) (runs []domain.RunUse, from time.Time, err error)

	RunInTx(ctx context.Context, fn func(Repo) error) error
}

// Deps are the collaborators of a Service.
type Deps struct {
	Repo      core.RepoFor[Repo]
	Requester core.Requester
	Live      core.LiveConnectionLister
	Clock     timex.Clock
	Logger    *slog.Logger
}

// Service stores and reads CPU and memory history.
type Service struct {
	Deps
	cache cache
	reads *orggate.Gate
	// expired is when each org last had its old usage removed (Unix ms, in steps of
	// rollEvery). Disposable: without it that is done once more.
	expired sync.Map
}

// New returns a Service.
func New(d Deps) *Service { return &Service{Deps: d, reads: orggate.New(maxBigReads)} }

// ask sends a request to Hub and decodes its answer. Hub gives a daemon
// msg.UsageTimeout, so this waits a moment longer.
func (s *Service) ask(ctx context.Context, topic string, req, reply any) error {
	data, err := wire.Encode(req)
	if err != nil {
		return err
	}
	raw, err := s.Requester.Request(ctx, topic, data, msg.UsageTimeout+2*time.Second)
	if err != nil {
		return err
	}
	return wire.Decode(raw, reply)
}
