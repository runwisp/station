package orgshandlers_test

import (
	"context"
	"sync"

	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
	"github.com/runwisp/station-backend/internal/testutil/platformfake"
)

// fullRepo satisfies both authsvc.Repo and orgmgmt.Repo, without
// transactionality.
type fullRepo struct{ *platformfake.Repo }

func (r fullRepo) RunInTx(_ context.Context, fn func(orgmgmt.Repo) error) error { return fn(r) }

type stubProvisioner struct {
	calls []string
	mu    sync.Mutex
}

func (p *stubProvisioner) ProvisionOrg(_ context.Context, orgID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, orgID)
	return nil
}
