// Package orgpurge removes the data of a deleted organization. Deleting an org
// (orgmgmt.DeleteOrg) only marks it deleting and publishes
// events.org.{orgId}.deleted. The Purger keeps the orgs still to purge and
// wakes each; the worker's claim of such an org runs Purge instead of a normal
// cycle: it deletes the org's stored objects, every org-table row
// (orgrepo.DeleteOrgData) and finally its platform rows, leaving a tombstone.
// Each step can run again, so a failed purge is retried at the org's next
// claim, and Load picks up every org a restart left marked deleting.
package orgpurge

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
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Platform is the platform-DB surface the purge needs (*platformrepo.Repo).
type Platform interface {
	GetOrganizationByID(ctx context.Context, id string) (domain.Organization, error)
	ListOrganizationIDsByStatus(ctx context.Context, status domain.OrgStatus) ([]string, error)
	FinishOrganizationDelete(ctx context.Context, orgID string, at time.Time) error
}

// OrgRepo is the per-org surface the purge needs (*orgrepo.Repo).
type OrgRepo interface {
	DeleteOrgData(ctx context.Context) error
}

// Blobs is the log store surface the purge needs (fsblob.Store).
type Blobs interface {
	DeleteOrg(ctx context.Context, orgID string) error
}

// RepoFor opens an OrgRepo for one org; the closer must be invoked.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (OrgRepo, func(), error)
}

// Deps groups the Purger's collaborators.
type Deps struct {
	Platform  Platform
	Repos     RepoFor
	Blobs     Blobs
	Wake      *memstate.WakeIndex
	Publisher core.EventPublisher
	Clock     timex.Clock
	Logger    *slog.Logger
}

// Purger holds the orgs waiting for their purge and runs it.
type Purger struct {
	d       Deps
	mu      sync.Mutex
	pending map[string]struct{}
}

// New builds a Purger.
func New(d Deps) *Purger {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	return &Purger{d: d, pending: map[string]struct{}{}}
}

// Load queues every org still marked deleting: a purge a restart cut short or
// one that never got to run. It also deletes the stored objects of every org
// already purged: the blob store forgets those orgs on restart, and a
// daemon's signed upload URLs outlive the purge by up to a day, so they could
// recreate the org's folder with nothing left to ever remove it. Deleting
// marks the org refused again and sweeps anything such an upload wrote.
func (p *Purger) Load(ctx context.Context) error {
	ids, err := p.d.Platform.ListOrganizationIDsByStatus(ctx, domain.OrgDeleting)
	if err != nil {
		return fmt.Errorf("orgpurge: list deleting orgs: %w", err)
	}
	for _, id := range ids {
		p.add(ctx, id)
	}
	gone, err := p.d.Platform.ListOrganizationIDsByStatus(ctx, domain.OrgDeleted)
	if err != nil {
		return fmt.Errorf("orgpurge: list deleted orgs: %w", err)
	}
	for _, id := range gone {
		if err := p.d.Blobs.DeleteOrg(ctx, id); err != nil {
			p.d.Logger.Warn("orgpurge: sweep a deleted org's objects", "orgId", id, "err", err)
		}
	}
	return nil
}

// Deleted handles events.org.{orgId}.deleted. An org still marked deleting is
// queued; the announcement Purge makes once done finds the org deleted and is
// ignored.
func (p *Purger) Deleted(ctx context.Context, orgID string) {
	org, err := p.d.Platform.GetOrganizationByID(ctx, orgID)
	if errors.Is(err, core.ErrNotFound) || (err == nil && org.Status != domain.OrgDeleting) {
		return
	}
	// On a lookup error queue it anyway: Purge reads the status again.
	p.add(ctx, orgID)
}

// add queues orgID and wakes it now, so the worker's next claim purges it.
func (p *Purger) add(ctx context.Context, orgID string) {
	p.mu.Lock()
	p.pending[orgID] = struct{}{}
	p.mu.Unlock()
	if err := p.d.Wake.Bump(ctx, orgID, p.d.Clock.Now().UnixMilli()); err != nil {
		p.d.Logger.Warn("orgpurge: wake deleted org", "orgId", orgID, "err", err)
	}
}

// PurgeIfPending is the worker's hook for a claimed org. It returns false for
// an org that isn't waiting for its purge, which then runs its normal cycle.
// Otherwise it purges the org and, once that succeeds, forgets it.
func (p *Purger) PurgeIfPending(ctx context.Context, orgID string) (bool, error) {
	p.mu.Lock()
	_, ok := p.pending[orgID]
	p.mu.Unlock()
	if !ok {
		return false, nil
	}
	if err := p.Purge(ctx, orgID); err != nil {
		return true, err
	}
	p.mu.Lock()
	delete(p.pending, orgID)
	p.mu.Unlock()
	return true, nil
}

// Purge removes the data of orgID if it is marked deleting; any other org is
// left alone, so purging twice is a no-op.
func (p *Purger) Purge(ctx context.Context, orgID string) error {
	org, err := p.d.Platform.GetOrganizationByID(ctx, orgID)
	if errors.Is(err, core.ErrNotFound) {
		return nil
	} else if err != nil {
		return fmt.Errorf("get org: %w", err)
	}
	if org.Status != domain.OrgDeleting {
		return nil
	}
	if err := p.purgeOrgData(ctx, orgID); err != nil {
		return err
	}
	if err := p.d.Platform.FinishOrganizationDelete(ctx, orgID, p.d.Clock.Now().UTC()); err != nil {
		return fmt.Errorf("finish: %w", err)
	}
	// Announce again: a daemon that reconnected while its token still existed
	// is closed now that it doesn't.
	if err := p.d.Publisher.Publish(ctx, msg.TopicOrgDeleted(orgID), msg.OrgDeletedEvent{OrgID: orgID}); err != nil {
		p.d.Logger.Warn("orgpurge: publish org deleted", "orgId", orgID, "err", err)
	}
	p.d.Logger.Info("orgpurge: organization purged", "orgId", orgID)
	return nil
}

// purgeOrgData deletes the org's stored objects, then its rows. Objects go by
// folder, not by the rows' log paths: an object no row points to must not
// outlive the org either.
func (p *Purger) purgeOrgData(ctx context.Context, orgID string) error {
	if err := p.d.Blobs.DeleteOrg(ctx, orgID); err != nil {
		return fmt.Errorf("delete stored objects: %w", err)
	}
	repo, release, err := p.d.Repos.Open(ctx, orgID)
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	defer release()
	if err := repo.DeleteOrgData(ctx); err != nil {
		return fmt.Errorf("delete org data: %w", err)
	}
	return nil
}
