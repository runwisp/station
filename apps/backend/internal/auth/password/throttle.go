package password

import (
	"context"
	"errors"
	"time"
)

// ErrTooManyAttempts is returned by Throttle once an account has had
// MaxAttempts password checks within AttemptWindow.
var ErrTooManyAttempts = errors.New("password: too many attempts")

// MaxAttempts password checks per account per AttemptWindow. The per-IP
// limits don't stop guesses spread over many addresses, nor a stolen session
// guessing the password through the re-authenticating routes (change
// password, change email, delete org or account) to take the account for good.
// Counted per account; at sign-in a browser the owner signed in from before
// counts against its own device token instead, so someone hammering an
// address doesn't lock its owner out.
const (
	MaxAttempts   = 10
	AttemptWindow = 15 * time.Minute
)

// AttemptLimiter counts attempts per key and bucket in fixed windows
// (memstate.RateLimiter).
type AttemptLimiter interface {
	Allow(ctx context.Context, key, bucket string, limit int, window time.Duration) (bool, time.Duration, error)
}

// Throttle counts one password check against account (a user ID, or the
// address at sign-in) and returns
// ErrTooManyAttempts past the limit. Call it before Check. A nil limiter (rate
// limiting off) or a limiter error lets the check through.
func Throttle(ctx context.Context, l AttemptLimiter, account string) error {
	if l == nil {
		return nil
	}
	if ok, _, err := l.Allow(ctx, account, "password", MaxAttempts, AttemptWindow); err == nil && !ok {
		return ErrTooManyAttempts
	}
	return nil
}
