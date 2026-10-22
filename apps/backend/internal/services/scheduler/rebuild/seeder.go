// Package rebuild keeps the scheduler's wake index complete. The index lives in
// memory, so it starts empty on every boot: the Seeder refills it from the
// platform DB at once, then re-asserts it periodically as a backstop.
package rebuild

import (
	"context"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// PlatformOrgLister returns the active org ids in the platform DB.
// 'provisioning'/stale rows (no schema) are excluded so the seeder never
// touches a schema that does not exist.
type PlatformOrgLister interface {
	ListActiveOrganizationIDs(ctx context.Context) ([]string, error)
}

// SeedInterval is how often the seeder re-asserts wake-index completeness. It
// bounds the recovery time for an org missing from the wake index (one created
// since boot that no event has woken yet, say).
const SeedInterval = 10 * time.Minute

// Seeder periodically adds any missing platform org into the wake index;
// present members keep their scores. The steady-state cost is one platform-DB
// id list + one batched add per interval, and the only behavioral effect is
// that genuinely missing orgs become due immediately (their first processOrg
// pass then parks them precisely).
//
// This is deliberate timeout-style reconciliation, not event polling: state
// changes still flow via events; the seeder only repairs the index those
// events depend on.
type Seeder struct {
	Orgs     PlatformOrgLister
	Wake     *memstate.WakeIndex
	Clock    timex.Clock
	Logger   *slog.Logger
	Interval time.Duration // default SeedInterval
}

// Run loops until ctx is cancelled. The first pass runs at once: the wake
// index starts empty on boot and nothing else refills it, so a delay would
// leave orgs with due work idle for up to an interval.
func (s *Seeder) Run(ctx context.Context) error {
	interval := s.Interval
	if interval <= 0 {
		interval = SeedInterval
	}
	logger := s.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s.seed(ctx, logger)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-s.Clock.After(interval):
		}
		s.seed(ctx, logger)
	}
}

func (s *Seeder) seed(ctx context.Context, logger *slog.Logger) {
	ids, err := s.Orgs.ListActiveOrganizationIDs(ctx)
	if err != nil {
		logger.Warn("wake seeder: list orgs", "err", err)
		return
	}
	if err := s.Wake.EnsureMembers(ctx, ids, s.Clock.Now().UnixMilli()); err != nil {
		logger.Warn("wake seeder: ensure members", "err", err)
		return
	}
	logger.Debug("wake seeder: pass complete", "orgs", len(ids))
}
