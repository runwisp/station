package password_test

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// MaxAttempts checks pass per account, the next is refused, and another
// account keeps its own count. A nil limiter (rate limiting off) never refuses.
func TestThrottle(t *testing.T) {
	ctx := context.Background()
	l := memstate.NewRateLimiter(nil)
	for i := range password.MaxAttempts {
		if err := password.Throttle(ctx, l, "u1"); err != nil {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	if err := password.Throttle(ctx, l, "u1"); !errors.Is(err, password.ErrTooManyAttempts) {
		t.Fatalf("past the limit: err = %v, want ErrTooManyAttempts", err)
	}
	if err := password.Throttle(ctx, l, "u2"); err != nil {
		t.Fatalf("other account: %v", err)
	}
	if err := password.Throttle(ctx, nil, "u1"); err != nil {
		t.Fatalf("nil limiter: %v", err)
	}
}
