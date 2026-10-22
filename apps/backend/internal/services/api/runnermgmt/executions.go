package runnermgmt

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// ListExecutionsByRunner reads one page of the runs assigned to runnerID that
// f matches; total is set on the first page only.
func (s *Service) ListExecutionsByRunner(ctx context.Context, orgID, runnerID string, f domain.ExecutionListFilter) (execs []domain.Execution, more bool, total *int, err error) {
	err = s.withRepo(ctx, orgID, func(repo Repo) error {
		if err := requireRunnerExists(ctx, repo, runnerID); err != nil {
			return err
		}
		f.RunnerID = runnerID
		var err error
		execs, more, total, err = pagecursor.Read(f.Limit, f.After == nil,
			func(limit int) ([]domain.Execution, error) {
				f := f
				f.Limit = limit
				return repo.ListExecutionsByRunnerID(ctx, runnerID, f)
			},
			func(limit int) (int, error) { return repo.CountExecutionsFiltered(ctx, f, limit) })
		return err
	})
	if err != nil && !errors.Is(err, ErrRunnerNotFound) {
		err = fmt.Errorf("runnermgmt: list executions: %w", err)
	}
	return execs, more, total, err
}
