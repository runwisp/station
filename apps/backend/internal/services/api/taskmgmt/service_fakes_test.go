package taskmgmt

import (
	"context"
	"encoding/json"

	"github.com/runwisp/station-backend/internal/testutil/orgfake"
)

type fakeRepo struct{ *orgfake.TaskRepo }

func (r *fakeRepo) RunInTx(_ context.Context, fn func(Repo) error) error { return fn(r) }

type fakeRepoFor struct {
	*orgfake.ByOrg[*orgfake.TaskRepo]
}

func newFakeRepoFor() *fakeRepoFor { return &fakeRepoFor{orgfake.NewByOrg(orgfake.NewTaskRepo)} }

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (Repo, func(), error) {
	return &fakeRepo{f.Get(orgID)}, func() {}, nil
}

// testScript is a valid script for tests that don't care which.
var testScript = json.RawMessage(`{"type":"shell","script":"echo hi"}`)

// createOne creates in on its one runner, with testScript when in has none.
func createOne(svc *Service, ctx context.Context, orgID string, in CreateTaskInput) (TaskWithChildren, error) {
	if len(in.Script) == 0 {
		in.Script = testScript
	}
	out, err := svc.CreateTask(ctx, orgID, in)
	if err != nil {
		return TaskWithChildren{}, err
	}
	return out[0], nil
}
