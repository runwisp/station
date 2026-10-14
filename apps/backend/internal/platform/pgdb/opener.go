package pgdb

import (
	"context"
	"database/sql"
	"errors"

	"github.com/runwisp/station-backend/internal/core"
)

// Opener implements core.OrgDBOpener over the org pool (OpenOrg). Every org
// shares the same tables, so Open hands out the pool itself, with no round
// trip: the org repo scopes each query to the org id.
type Opener struct {
	db *sql.DB
}

// NewOpener hands out pool.
func NewOpener(pool *sql.DB) *Opener {
	return &Opener{db: pool}
}

var _ core.OrgDBOpener = (*Opener)(nil)

// Open returns the org pool; release is a no-op.
func (o *Opener) Open(_ context.Context, orgID string) (core.OrgDB, func(), error) {
	if orgID == "" {
		return nil, func() {}, errors.New("pgdb: empty org id")
	}
	return o.db, func() {}, nil
}

// Provisioner implements core.OrgProvisioner. An org needs nothing created up
// front: its rows land in the shared org tables, migrated at boot.
type Provisioner struct{}

var _ core.OrgProvisioner = Provisioner{}

// ProvisionOrg does nothing.
func (Provisioner) ProvisionOrg(context.Context, string) error { return nil }
