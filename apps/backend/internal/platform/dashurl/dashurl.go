// Package dashurl resolves the dashboard's public origin, the base of links in
// emails and notifications: RUNWISP_DASH_URL when set, otherwise the origin the
// instance operator (the first account) last signed in through, kept in the
// platform database.
package dashurl

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/runwisp/station-backend/internal/platform/config"
)

// Store persists the learned origin.
type Store interface {
	DashURL(ctx context.Context) (string, error)
	SetDashURL(ctx context.Context, url string) error
}

// URL is the resolved dashboard origin. One value is shared by every module of
// the station process, so an origin learned by the api reaches the scheduler's
// notification links at once. A nil *URL resolves to "".
type URL struct {
	env     string
	store   Store
	logger  *slog.Logger
	learned atomic.Pointer[string]
}

// New returns a URL pinned to env when it is set; otherwise it serves what Load
// read and Learn records. store and logger may be nil when env is set.
func New(env string, store Store, logger *slog.Logger) *URL {
	return &URL{env: env, store: store, logger: logger}
}

// Load reads the learned origin from the store. Call it once at boot.
func (u *URL) Load(ctx context.Context) error {
	if u.env != "" {
		return nil
	}
	url, err := u.store.DashURL(ctx)
	if err != nil {
		return err
	}
	u.learned.Store(&url)
	return nil
}

// Get returns the dashboard origin, "" while none is known.
func (u *URL) Get() string {
	if u == nil {
		return ""
	}
	if u.env != "" {
		return u.env
	}
	if p := u.learned.Load(); p != nil {
		return *p
	}
	return ""
}

// Pinned returns RUNWISP_DASH_URL, "" when unset.
func (u *URL) Pinned() string {
	if u == nil {
		return ""
	}
	return u.env
}

// Learn records the origin the request in ctx reached the station through (see
// WithRequestOrigin). Callers invoke it only for the instance operator's
// sign-in. A loopback origin never replaces a public one, so signing in
// through an SSH tunnel doesn't break everyone's links. Failures are logged,
// not returned: a sign-in shouldn't fail over this.
func (u *URL) Learn(ctx context.Context) {
	origin := RequestOrigin(ctx)
	if u == nil || u.env != "" || origin == "" {
		return
	}
	cur := u.Get()
	if origin == cur || (cur != "" && config.IsLoopbackURL(origin) && !config.IsLoopbackURL(cur)) {
		return
	}
	if err := u.store.SetDashURL(ctx, origin); err != nil {
		u.logger.Warn("could not store the dashboard URL", "url", origin, "err", err)
		return
	}
	u.learned.Store(&origin)
	u.logger.Info("dashboard URL learned from the instance operator's sign-in; set RUNWISP_DASH_URL to pin it", "url", origin)
}

type originKey struct{}

// WithRequestOrigin records the request's public origin ("scheme://host").
func WithRequestOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// RequestOrigin reports what WithRequestOrigin recorded; "" when absent.
func RequestOrigin(ctx context.Context) string {
	v, _ := ctx.Value(originKey{}).(string)
	return v
}
