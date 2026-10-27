// Package router assembles the chi mux + huma API for the api module.
//
// chi owns the mux and the standard func(http.Handler) http.Handler middleware
// chain (request id, recoverer, access log, CSRF, session lookup, idempotency).
// huma owns operation registration + OpenAPI generation. RegisterRoutes is the
// shared entry point used by both the running service and the gen-openapi
// generator.
package router

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime/pprof"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/idempotency"
	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/auth/oidc"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/services/api/auditlog"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
	apitokenshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/apitokens"
	audithandlers "github.com/runwisp/station-backend/internal/services/api/handlers/audit"
	authhandlers "github.com/runwisp/station-backend/internal/services/api/handlers/auth"
	healthhandlers "github.com/runwisp/station-backend/internal/services/api/handlers/health"
	inviteshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/invites"
	licensehandlers "github.com/runwisp/station-backend/internal/services/api/handlers/license"
	membershandlers "github.com/runwisp/station-backend/internal/services/api/handlers/members"
	notificationshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/notifications"
	orgshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/orgs"
	roleshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/roles"
	runnershandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runners"
	runnertokenshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runnertokens"
	runshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runs"
	taskshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/tasks"
	"github.com/runwisp/station-backend/internal/services/api/instancemgmt"
	"github.com/runwisp/station-backend/internal/services/api/notifymgmt"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
	"github.com/runwisp/station-backend/internal/services/api/sse"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
)

// APIVersion is stamped into OpenAPI Info. GET /api/v1/me and the ops
// listener's /healthz report the release (buildinfo.Version) instead.
const APIVersion = "1.0.0"

// No DTO slice is ever nil (handlers initialize them to []T{}), so the spec
// must not declare arrays nullable, as huma does by default. Set in init so
// it holds before any schema is built, here and in cmd/gen-openapi.
func init() { huma.DefaultArrayNullable = false }

// Deps holds the collaborators the router fans out to handlers.
type Deps struct {
	Logger   *slog.Logger
	Sessions core.SessionStore
	// APITokens resolves `Authorization: Bearer rwapi_...` org API tokens
	// (satisfied by *orgmgmt.Service). nil disables bearer auth.
	APITokens    core.APITokenAuthenticator
	Idempotency  *memstate.IdempotencyStore
	Auth         *authsvc.Service
	OrgMgmt      *orgmgmt.Service
	RunnerMgmt   *runnermgmt.Service
	TaskMgmt     *taskmgmt.Service
	DispatchMgmt *dispatchmgmt.Service
	// NotifyMgmt backs the notifier/route/inbox endpoints. nil for gen-openapi.
	NotifyMgmt *notifymgmt.Service
	// Audit backs the audit log read. nil for gen-openapi.
	Audit *auditlog.Service
	// LogReplay backs the on-demand log range endpoint (scroll-up paging).
	// Satisfied by *logreplay.Service; may be nil for gen-openapi.
	LogReplay runshandlers.Replayer
	// LogSearch backs the per-execution and task-scoped log search endpoints.
	// Satisfied by *logsearch.Service; may be nil for gen-openapi.
	LogSearch runshandlers.Searcher
	// SSEHandler serves the live log-tail SSE endpoint. Mounted as a raw
	// chi route (not via huma) since SSE doesn't fit the OpenAPI
	// request/response model. May be nil for gen-openapi.
	SSEHandler *sse.Handler
	// InboxSSEHandler serves the live in-app notification SSE stream, also a
	// raw chi route. May be nil for gen-openapi.
	InboxSSEHandler *sse.InboxHandler
	// ServiceStatusSSEHandler serves the live per-task service-status SSE
	// stream, also a raw chi route. May be nil for gen-openapi.
	ServiceStatusSSEHandler *sse.ServiceStatusHandler
	// LogSearchSSEHandler serves the org-wide log search stream, also a raw
	// chi route. May be nil for gen-openapi.
	LogSearchSSEHandler *sse.SearchHandler
	// Streams, when non-nil, ends every SSE stream once it is done (the
	// station's run context). A stream never finishes on its own and
	// http.Server.Shutdown waits for in-flight handlers, so without it one open
	// dashboard tab holds a graceful stop for the whole shutdown grace. nil
	// leaves the streams tied to the request alone (gen-openapi, tests).
	Streams context.Context
	// Metrics, when non-nil, instruments every request with a histogram.
	// /metrics itself is served by the separate MetricsAddr server, not the
	// public mux. nil is safe (used by gen-openapi).
	Metrics *metrics.Registry
	// RateLimiter, when non-nil, fixed-window-limits the unauthenticated auth
	// + runner-sync routes by client IP. nil disables limiting (gen-openapi,
	// tests that don't exercise it).
	RateLimiter httpx.RateLimiter
	// TrustedProxies are the CIDRs whose forwarding headers are believed when
	// resolving client IPs (rate-limit keys, session metadata). nil/empty
	// means the transport peer always wins. Parsed from
	// cfg.HTTP.TrustedProxyPrefixes() in main.
	TrustedProxies []netip.Prefix
	// Registry is the read-only live runner-connection registry the task/runner
	// execution-list handlers consult to stamp pending rows with runnerOnline.
	// May be nil (gen-openapi); the resolver degrades to unknown.
	Registry core.LiveConnectionLister
	// Requester asks the hub to command a runner's daemons (restart, upgrade,
	// service control) and waits for their results. nil for gen-openapi.
	Requester core.Requester
	// License backs GET /api/v1/license, the licensee in /me and the
	// licensed features. nil for gen-openapi.
	License core.License
	// InstallationOperator returns the account that claimed the setup, the
	// only one shown the license's machine counts. nil for gen-openapi.
	InstallationOperator func(context.Context) (string, error)
	// PublicURL resolves the station's public origin for /me (the connect
	// wizard's default station URL). nil leaves it empty.
	PublicURL func() string
	// LatestVersion is a newer Station release the update check found, for
	// /me. nil reports none.
	LatestVersion func() string
	// Instance backs the operator's GET /api/v1/instance; LiveMachines
	// counts the machines connected now. nil for gen-openapi.
	Instance     *instancemgmt.Service
	LiveMachines core.LiveMachineLister
}

// Rate-limit budgets for the unauthenticated routes, per client IP. Generous
// enough for humans/automation, tight enough to blunt credential stuffing,
// password-reset email bombing and invite probing. Routes behind Auth
// are never limited here.
const (
	rlLoginPerMin    = 20 // /auth/login: credential stuffing
	rlSignupPerHour  = 10 // /auth/signup: open-signup spam
	rlForgotPer15Min = 5  // /auth/forgot-password: real SMTP send + DB write
	rlTokenPerMin    = 20 // reset/verify token endpoints
	rlOIDCPerMin     = 20 // /auth/oidc/*: provider round-trips
)

// rateLimitRules pins each protected path to its bucket + budget.
func rateLimitRules() []httpx.RateLimitRule {
	return []httpx.RateLimitRule{
		{Path: "/api/v1/auth/login", Bucket: "login", Limit: rlLoginPerMin, Window: time.Minute},
		{Path: "/api/v1/auth/signup", Bucket: "signup", Limit: rlSignupPerHour, Window: time.Hour},
		{Path: "/api/v1/auth/forgot-password", Bucket: "forgot", Limit: rlForgotPer15Min, Window: 15 * time.Minute},
		{Path: "/api/v1/auth/resend-verification", Bucket: "forgot", Limit: rlForgotPer15Min, Window: 15 * time.Minute},
		{Path: "/api/v1/auth/reset-password", Bucket: "reset", Limit: rlTokenPerMin, Window: time.Minute},
		{Path: "/api/v1/auth/verify-email", Bucket: "verify", Limit: rlTokenPerMin, Window: time.Minute},
		{Path: "/api/v1/auth/oidc/start", Bucket: "oidc", Limit: rlOIDCPerMin, Window: time.Minute},
		{Path: "/api/v1/auth/oidc/callback", Bucket: "oidc", Limit: rlOIDCPerMin, Window: time.Minute},
		{Path: "/api/v1/invites/lookup", Bucket: "invitelookup", Limit: rlTokenPerMin, Window: time.Minute},
	}
}

// New builds the chi mux and huma API and registers every operation. The
// returned http.Handler is what apiapp serves; the huma.API is
// returned so the gen-openapi generator can serialize the spec.
func New(deps Deps, cfg config.APIConfig) (chi.Router, huma.API) {
	mux := chi.NewRouter()

	mux.Use(profileOrg)
	if deps.Logger != nil {
		mux.Use(httpx.RequestID)
		mux.Use(httpx.Recoverer(deps.Logger))
		mux.Use(httpx.AccessLog(deps.Logger))
	}
	if deps.Metrics != nil {
		mux.Use(deps.Metrics.Instrument())
	}
	mux.Use(noStoreAPI)
	mux.Use(httpx.CSRF)
	clientIP := httpx.ClientIPResolver(deps.TrustedProxies, deps.Logger)
	if deps.RateLimiter != nil {
		mux.Use(httpx.RateLimitByPath(deps.RateLimiter, clientIP, rateLimitRules(), deps.Logger))
	}
	mux.Use(authhandlers.RequestContext(clientIP,
		func(r *http.Request) string { return httpx.RequestOrigin(deps.TrustedProxies, r) },
		func(r *http.Request) string { return httpx.UntrustedProxy(deps.TrustedProxies, r) }))
	var signIn chi.Middlewares
	if deps.Sessions != nil {
		signIn = append(signIn, middleware.Auth(deps.Sessions, cfg.Auth))
		if deps.Auth != nil {
			signIn = append(signIn, middleware.Revalidate(deps.Auth.RevalidateSession))
		}
	}
	if deps.APITokens != nil {
		signIn = append(signIn, middleware.BearerAuth(deps.APITokens))
	}
	mux.Use(signIn...)
	if deps.Idempotency != nil {
		mux.Use(idempotency.Middleware(deps.Idempotency, middleware.SessionFromContext))
	}

