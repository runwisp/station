package schedulerapp

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// tokenExpiryWarning is how long before a runner token expires
// runner.token_expiring is raised.
const tokenExpiryWarning = 14 * 24 * time.Hour

// tokenExpiry raises runner.token_expiring once per token, tokenExpiryWarning
// before it expires. A token is armed when it authenticates a daemon (API's
// token_used event), so after a restart the daemon's reconnect arms it again;
// one already inside the window then warns again. Revoking the token, or
// deleting its runner, disarms it (the cmd.runner.disconnect API sends).
type tokenExpiry struct {
	raise func(ctx context.Context, ev msg.NotificationRaisedEvent)
	clock timex.Clock
	log   *slog.Logger

	mu sync.Mutex
	// armed is keyed by token hash; the channel disarms a pending timer.
	// ponytail: a fired entry stays until its token is revoked, one per token
	// seen since boot; prune at expiry if that ever matters.
	armed map[string]armedToken
}

type armedToken struct {
	orgID, runnerID string
	disarm          chan struct{}
}

func newTokenExpiry(raise func(context.Context, msg.NotificationRaisedEvent), clock timex.Clock, log *slog.Logger) *tokenExpiry {
	return &tokenExpiry{raise: raise, clock: clock, log: log, armed: map[string]armedToken{}}
}

// subscribe arms on token_used and disarms on cmd.runner.disconnect. Fan-out:
// the timers are this process's own.
func (t *tokenExpiry) subscribe(ctx context.Context, bus core.Subscriber) error {
	if err := bus.Subscribe(ctx, msg.TopicFilterEventsRunnerTokenUsed, "", func(m core.InboundMessage) {
		var ev msg.RunnerTokenUsedEvent
		if err := wire.Decode(m.Data, &ev); err != nil || ev.TokenHash == "" {
			t.log.Warn("token expiry: bad token used event", "err", err)
			return
		}
		t.arm(ctx, ev)
	}); err != nil {
		return fmt.Errorf("subscribe token used: %w", err)
	}
	if err := bus.Subscribe(ctx, msg.TopicFilterCmdRunnerDisconnect, "", func(m core.InboundMessage) {
		var cmd msg.RunnerDisconnectCmd
		if err := wire.Decode(m.Data, &cmd); err != nil {
			t.log.Warn("token expiry: bad runner disconnect", "err", err)
			return
		}
		t.disarm(cmd)
	}); err != nil {
		return fmt.Errorf("subscribe runner disconnect: %w", err)
	}
	return nil
}

// arm schedules the warning for a token not armed yet, or raises it now when
// the token is already inside the window.
func (t *tokenExpiry) arm(ctx context.Context, ev msg.RunnerTokenUsedEvent) {
	t.mu.Lock()
	if _, ok := t.armed[ev.TokenHash]; ok {
		t.mu.Unlock()
		return
	}
	disarm := make(chan struct{})
	t.armed[ev.TokenHash] = armedToken{orgID: ev.OrgID, runnerID: ev.RunnerID, disarm: disarm}
	t.mu.Unlock()

	wait := ev.ExpiresAt.Add(-tokenExpiryWarning).Sub(t.clock.Now())
	if wait <= 0 {
		t.warn(ctx, ev)
		return
	}
	// Created here, not in the goroutine, so a test advancing a fake clock
	// right after arm cannot miss it.
	timer := t.clock.NewTimer(wait)
	go func() {
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-disarm:
		case <-timer.C():
			// select picks at random when both are ready: a disarm that
			// came first still wins.
			select {
			case <-disarm:
			default:
				t.warn(ctx, ev)
			}
		}
	}()
}

// disarm forgets the revoked token, or every token of a deleted runner.
func (t *tokenExpiry) disarm(cmd msg.RunnerDisconnectCmd) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for hash, a := range t.armed {
		if a.orgID != cmd.OrgID || a.runnerID != cmd.RunnerID || (cmd.TokenHash != "" && hash != cmd.TokenHash) {
			continue
		}
		close(a.disarm)
		delete(t.armed, hash)
	}
}

func (t *tokenExpiry) warn(ctx context.Context, ev msg.RunnerTokenUsedEvent) {
	days, unit := int(math.Ceil(ev.ExpiresAt.Sub(t.clock.Now()).Hours()/24)), "days"
	if days == 1 {
		unit = "day"
	}
	t.raise(ctx, msg.NotificationRaisedEvent{
		OrgID:    ev.OrgID,
		RunnerID: ev.RunnerID,
		Kind:     string(domain.KindRunnerTokenExpiring),
		Detail: fmt.Sprintf("A token runner %s connects with expires in %d %s. Rotate it: create a new token, "+
			"put it in the daemon's config, then revoke the old one.", ev.RunnerID, days, unit),
	})
}
