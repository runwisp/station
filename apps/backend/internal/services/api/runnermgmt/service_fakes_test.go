package runnermgmt

import (
	"context"
	"errors"

	"github.com/runwisp/station-backend/internal/testutil/orgfake"

	"github.com/runwisp/station-backend/internal/domain"
)

type fakeRepo struct{ *orgfake.RunnerRepo }

func (r *fakeRepo) InsertRunner(_ context.Context, runner domain.Runner) (domain.Runner, error) {
	r.Lock()
	defer r.Unlock()
	if _, ok := r.Runners[runner.ID]; ok {
		return domain.Runner{}, ErrRunnerAlreadyExists
	}
	r.Runners[runner.ID] = runner
	return runner, nil
}

type fakeRepoFor struct {
	*orgfake.ByOrg[*orgfake.RunnerRepo]
}

func newFakeRepoFor() *fakeRepoFor { return &fakeRepoFor{orgfake.NewByOrg(orgfake.NewRunnerRepo)} }

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (Repo, func(), error) {
	return &fakeRepo{f.Get(orgID)}, func() {}, nil
}

// fakeLive is a LiveRegistry stub returning a fixed set of live connections.
type fakeLive struct{ conns []domain.RunnerConnection }

func (f *fakeLive) ListForOrg(_ context.Context, _, _ string) ([]domain.RunnerConnection, error) {
	return f.conns, nil
}

type failingArchives struct{}

func (failingArchives) Delete(context.Context, string, []string) error {
	return errors.New("disk gone")
}
