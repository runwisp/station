package taskshandlers_test

import (
	"context"

	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
	"github.com/runwisp/station-backend/internal/testutil/orgfake"
)

type fakeRepo struct{ *orgfake.TaskRepo }

func (r *fakeRepo) RunInTx(_ context.Context, fn func(taskmgmt.Repo) error) error { return fn(r) }

type fakeRepoFor struct {
	*orgfake.ByOrg[*orgfake.TaskRepo]
}

func newFakeRepoFor() *fakeRepoFor { return &fakeRepoFor{orgfake.NewByOrg(orgfake.NewTaskRepo)} }

func (f *fakeRepoFor) Open(_ context.Context, orgID string) (taskmgmt.Repo, func(), error) {
	return &fakeRepo{f.Get(orgID)}, func() {}, nil
}

// testScript is a valid script for tests that don't care which.
var testScript = map[string]any{"type": "shell", "script": "echo hi"}
