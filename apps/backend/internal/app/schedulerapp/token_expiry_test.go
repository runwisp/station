package schedulerapp

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func newTestTokenExpiry(t *testing.T) (*tokenExpiry, *timex.FakeClock, chan msg.NotificationRaisedEvent) {
	t.Helper()
	clock := timex.NewFakeAt(time.Unix(1_700_000_000, 0))
	raised := make(chan msg.NotificationRaisedEvent, 4)
	te := newTokenExpiry(func(_ context.Context, ev msg.NotificationRaisedEvent) { raised <- ev }, clock, slog.Default())
	return te, clock, raised
}

func tokenUsed(clock timex.Clock, hash string, expiresIn time.Duration) msg.RunnerTokenUsedEvent {
	return msg.RunnerTokenUsedEvent{OrgID: "org1", RunnerID: "box-1", TokenHash: hash, ExpiresAt: clock.Now().Add(expiresIn)}
}

func expectRaised(t *testing.T, raised chan msg.NotificationRaisedEvent, n int) {
	t.Helper()
	for i := range n {
		select {
		case ev := <-raised:
			if ev.Kind != string(domain.KindRunnerTokenExpiring) || ev.RunnerID != "box-1" {
				t.Fatalf("raised %+v", ev)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("got %d warnings, want %d", i, n)
		}
	}
	select {
	case ev := <-raised:
		t.Fatalf("extra warning %+v", ev)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestTokenExpiry_WarnsOnceTwoWeeksBefore(t *testing.T) {
	te, clock, raised := newTestTokenExpiry(t)
	ctx := t.Context()
	day := 24 * time.Hour

	te.arm(ctx, tokenUsed(clock, "h1", 30*day))
	expectRaised(t, raised, 0)

	clock.Advance(16*day - time.Second)
	expectRaised(t, raised, 0)
	clock.Advance(time.Second)
	expectRaised(t, raised, 1)

	// Reconnects with the same token stay silent.
	te.arm(ctx, tokenUsed(clock, "h1", 14*day))
	expectRaised(t, raised, 0)
}

func TestTokenExpiry_InsideWindowWarnsNow(t *testing.T) {
	te, clock, raised := newTestTokenExpiry(t)
	te.arm(t.Context(), tokenUsed(clock, "h1", 3*24*time.Hour))
	select {
	case ev := <-raised:
		if !strings.Contains(ev.Detail, "3 days") {
			t.Fatalf("detail = %q", ev.Detail)
		}
	default:
		t.Fatal("no warning for a token inside the window")
	}
	te.arm(t.Context(), tokenUsed(clock, "h1", 3*24*time.Hour))
	expectRaised(t, raised, 0)
}

func TestTokenExpiry_RevokeDisarms(t *testing.T) {
	te, clock, raised := newTestTokenExpiry(t)
	ctx := t.Context()
	te.arm(ctx, tokenUsed(clock, "h1", 30*24*time.Hour))
	te.arm(ctx, tokenUsed(clock, "h2", 30*24*time.Hour))
	te.disarm(msg.RunnerDisconnectCmd{OrgID: "org1", RunnerID: "box-1", TokenHash: "h1"})
	clock.Advance(20 * 24 * time.Hour)
	expectRaised(t, raised, 1) // h2 only

	// Deleting the runner disarms all its tokens.
	te.arm(ctx, tokenUsed(clock, "h3", 30*24*time.Hour))
	te.disarm(msg.RunnerDisconnectCmd{OrgID: "org1", RunnerID: "box-1"})
	clock.Advance(20 * 24 * time.Hour)
	expectRaised(t, raised, 0)
}
