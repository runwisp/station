package router

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/rbac"
)

// streamRecheck is how often an open SSE stream runs its authorization again.
// A var so tests can shorten it.
var streamRecheck = 20 * time.Second

// recheck ends a stream once its caller would no longer be let in. A stream
// authorizes when it opens and can then stay open for days, still streaming
// to a member removed since, a revoked API token or a signed-out session.
// Every streamRecheck it runs the request through auth (sign-in and org
// scoping) again with no session in it, and cancels the request when allowed
// refuses the outcome.
func recheck(auth chi.Middlewares, allowed func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			r = r.WithContext(ctx)
			go func() {
				t := time.NewTicker(streamRecheck)
				defer t.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-t.C:
					}
					ok := false
					probe := auth.HandlerFunc(func(_ http.ResponseWriter, pr *http.Request) { ok = allowed(pr) })
					probe.ServeHTTP(discard{}, r.WithContext(middleware.WithoutSession(ctx)))
					if !ok {
						cancel()
						return
					}
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// streamAllowed is the streams' own check (sse.authorizeSSE) on a request
// auth has run over: a session scoped to the path's org that holds perm.
func streamAllowed(r *http.Request, tasks middleware.TaskRunners, runs middleware.ExecutionTasks, perm string) bool {
	sess, ok := middleware.SessionFromContext(r.Context())
	if !ok || sess.ActiveOrgID == "" || sess.ActiveOrgID != chi.URLParam(r, "orgId") {
		return false
	}
	return middleware.Permitted(r.Context(), tasks, runs, sess, perm, func(name string) string { return chi.URLParam(r, name) })
}

// logSearchAllowed is the org-wide log search's own check: a session scoped
// to the path's org that may read some task's logs. The search narrows
// itself to the tasks the caller may read.
func logSearchAllowed(r *http.Request) bool {
	sess, ok := middleware.SessionFromContext(r.Context())
	if !ok || sess.ActiveOrgID == "" || sess.ActiveOrgID != chi.URLParam(r, "orgId") {
		return false
	}
	all, tasks := rbac.LogReadTasks(sess.Permissions)
	return all || len(tasks) > 0
}

// discard is a ResponseWriter for the recheck's probe, whose output nobody reads.
type discard struct{}

func (discard) Header() http.Header         { return http.Header{} }
func (discard) Write(b []byte) (int, error) { return len(b), nil }
func (discard) WriteHeader(int)             {}

// Live streams one caller and one org may hold open at once. Each holds a
// goroutine, a buffer and a socket until it ends, and the router's request
// limiter only counts opening them. A dashboard tab opens two or three.
const (
	maxSessionStreams = 16
	maxOrgStreams     = 512
)

// streamLimit answers 429 to a stream past maxSessionStreams for its session
// (or API token) or maxOrgStreams for its org.
func streamLimit() func(http.Handler) http.Handler {
	var (
		mu   sync.Mutex
		open = map[string]int{}
	)
	take := func(keys ...string) bool {
		mu.Lock()
		defer mu.Unlock()
		if open[keys[0]] >= maxSessionStreams || open[keys[1]] >= maxOrgStreams {
			return false
		}
		for _, k := range keys {
			open[k]++
		}
		return true
	}
	give := func(keys ...string) {
		mu.Lock()
		defer mu.Unlock()
		for _, k := range keys {
			if open[k]--; open[k] <= 0 {
				delete(open, k)
			}
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess, _ := middleware.SessionFromContext(r.Context())
			keys := []string{"s|" + sess.ID, "o|" + chi.URLParam(r, "orgId")}
			if !take(keys...) {
				http.Error(w, "too many live streams open", http.StatusTooManyRequests)
				return
			}
			defer give(keys...)
			next.ServeHTTP(w, r)
		})
	}
}
