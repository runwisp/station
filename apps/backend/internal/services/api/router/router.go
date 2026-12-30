// Package router assembles the chi mux + huma API for the api module.
//
// chi owns the mux and the standard func(http.Handler) http.Handler middleware
// chain (request id, recoverer, access log, CSRF, session lookup, idempotency).
// huma owns operation registration + OpenAPI generation. RegisterRoutes is the
// shared entry point used by both the running service and the gen-openapi
// generator.
package router

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"runtime/pprof"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"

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
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
	apitokenshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/apitokens"
	audithandlers "github.com/runwisp/station-backend/internal/services/api/handlers/audit"
	authhandlers "github.com/runwisp/station-backend/internal/services/api/handlers/auth"
	checkinshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/checkins"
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
	usagehandlers "github.com/runwisp/station-backend/internal/services/api/handlers/usage"
	"github.com/runwisp/station-backend/internal/services/api/instancemgmt"
	"github.com/runwisp/station-backend/internal/services/api/notifymgmt"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
	"github.com/runwisp/station-backend/internal/services/api/sse"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
	"github.com/runwisp/station-backend/internal/services/api/usagemgmt"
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
	// CheckIns backs the check-in endpoints and the public ping URL. nil for
	// gen-openapi.
	CheckIns *checkinmgmt.Service
	// Usage backs the CPU and memory history reads. nil for gen-openapi.
	Usage *usagemgmt.Service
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
	// TrustedProxies are the proxies whose forwarding headers are believed
	// when resolving client IPs (rate-limit keys, session metadata). nil
	// means the transport peer always wins. Parsed from
	// RUNWISP_HTTP_TRUSTED_PROXIES with httpx.ParseTrustedProxies.
	TrustedProxies *httpx.TrustedProxies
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
	mux.Use(gzipUsage)
	mux.Use(httpx.ValidText)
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

	humaCfg := huma.DefaultConfig("RunWisp Station API", APIVersion)
	humaCfg.OpenAPI.Info.Description = "Control-plane HTTP API for RunWisp Station."
	// huma's docs page loads its renderer from a CDN, which the dashboard CSP
	// blocks; the dashboard bundle serves a vendored copy at /api-docs/.
	humaCfg.DocsPath = ""
	asJSON := huma.Format{Marshal: huma.DefaultJSONFormat.Marshal, Unmarshal: httpx.UnmarshalJSON}
	humaCfg.Formats = map[string]huma.Format{"application/json": asJSON, "json": asJSON}
	api := humachi.New(mux, humaCfg)

	// A nil *authsvc.Service must stay a nil interface, or ForOrg would call
	// through it (gen-openapi builds the router without services).
	var orgPerms middleware.OrgPermissions
	if deps.Auth != nil {
		orgPerms = deps.Auth
	}
	var runTasks middleware.ExecutionTasks
	if deps.DispatchMgmt != nil {
		runTasks = deps.DispatchMgmt
	}
	api.UseMiddleware(middleware.Permissions(api, deps.TaskMgmt, runTasks, orgPerms))

	RegisterRoutes(api, deps, cfg)

	// The SSE routes are plain chi handlers, so they get the same org scoping
	// as the huma ones from this middleware.
	orgScope := middleware.OrgScope(orgPerms, func(r *http.Request) string { return chi.URLParam(r, "orgId") })
	streams := mux.With(endWith(deps.Streams), orgScope, streamLimit())
	var taskRunners middleware.TaskRunners
	if deps.TaskMgmt != nil {
		taskRunners = deps.TaskMgmt
	}
	probeAuth := append(slices.Clip(signIn), orgScope)
	again := func(perm string) func(http.Handler) http.Handler {
		return recheck(probeAuth, func(r *http.Request) bool {
			return streamAllowed(r, taskRunners, runTasks, perm)
		})
	}
	if deps.SSEHandler != nil {
		streams.With(again("logs.read")).Get(
			"/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/stream",
			deps.SSEHandler.ServeHTTP,
		)
	}
	if deps.InboxSSEHandler != nil {
		streams.With(again("notifications.read")).Get("/api/v1/orgs/{orgId}/notifications/stream", deps.InboxSSEHandler.ServeHTTP)
	}
	if deps.ServiceStatusSSEHandler != nil {
		streams.With(again("tasks.read")).Get("/api/v1/orgs/{orgId}/tasks/{taskId}/service/status/stream", deps.ServiceStatusSSEHandler.ServeHTTP)
	}
	if deps.LogSearchSSEHandler != nil {
		streams.With(recheck(probeAuth, logSearchAllowed)).Get("/api/v1/orgs/{orgId}/logs/search", deps.LogSearchSSEHandler.ServeHTTP)
	}
	// The public ping URL jobs call: the key in it is the credential, so no
	// session or org scope applies.
	if deps.CheckIns != nil {
		ping := checkinshandlers.PingHandler(deps.CheckIns, deps.RateLimiter, clientIP, cmp.Or(deps.Logger, slog.Default()))
		for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			mux.Method(m, checkinshandlers.PingPath, ping)
		}
	}
	// /metrics is intentionally NOT mounted here: it serves on the separate
	// ops listener (MetricsAddr) so it never sits on the public, internet-facing
	// listener. Metrics.Instrument() above still records every request.
	return mux, api
}

// noStoreAPI defaults every /api/* response to Cache-Control: no-store, so a
// caching or shared proxy in front of the station can never serve one user's JSON
// to another. It runs ahead of the handler, so a handler that sets its own
// policy (the SSE streams' no-cache) still wins. Non-API paths (the bundled
// dashboard's assets) keep their own caching.
func noStoreAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// gzipUsage compresses the usage charts' answers: lists of numbers, which shrink
// to about a tenth.
func gzipUsage(next http.Handler) http.Handler {
	zipped := chimiddleware.Compress(5, "application/json")(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && strings.HasSuffix(r.URL.Path, "/usage") {
			zipped.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// endWith cancels the request context once stop is done, so a handler that
// blocks on r.Context() (the SSE streams) returns and its connection goes idle
// for http.Server.Shutdown to close. A nil stop is a pass-through.
func endWith(stop context.Context) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if stop == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			defer context.AfterFunc(stop, cancel)()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// profileOrg runs an org's requests under the pprof label org=<orgId>, so a
// CPU profile can be split by org. The path is parsed here because chi has
// not routed yet.
func profileOrg(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1/orgs/")
		org, _, _ := strings.Cut(rest, "/")
		if !ok || org == "" {
			next.ServeHTTP(w, r)
			return
		}
		pprof.Do(r.Context(), pprof.Labels("org", org), func(ctx context.Context) {
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	})
}

// RegisterRoutes wires every huma operation. Split out so cmd/gen-openapi
// can call it against a stub-deps API just to pull the YAML out.
func RegisterRoutes(api huma.API, deps Deps, cfg config.APIConfig) {
	// A nil *orgmgmt.Service must stay a nil interface, or a name lookup
	// would call through it.
	var users core.UserNamer
	if deps.OrgMgmt != nil {
		users = deps.OrgMgmt
	}
	healthhandlers.Register(api)
	authhandlers.Register(api, authhandlers.Deps{
		Service: deps.Auth,
		Cfg:     cfg.Auth,
		Instance: authhandlers.InstanceDTO{
			SendmailEnabled:    cfg.Notify.SendmailPath != "",
			EmailEnabled:       cfg.SMTP.Enabled(),
			UpdateCheckEnabled: cfg.CheckUpdates,
		},
		License:       deps.License,
		PublicURL:     deps.PublicURL,
		LatestVersion: deps.LatestVersion,
	})
	// Validated at config load, so the error can't happen here.
	_, signupMode, _ := cfg.Access.Resolve(cfg.SMTP.Enabled())
	licensehandlers.Register(api, licensehandlers.Deps{
		License:      deps.License,
		Operator:     deps.InstallationOperator,
		Instance:     deps.Instance,
		LiveMachines: deps.LiveMachines,
		Settings: licensehandlers.InstanceSettings{
			SignupMode:     string(signupMode),
			EmailEnabled:   cfg.SMTP.Enabled(),
			OIDCEnabled:    cfg.OIDC.Enabled(),
			OIDCOnly:       cfg.OIDC.Only,
			OIDCEnterprise: oidc.EnterpriseIssuer(cfg.OIDC.Issuer),
			UpdateCheck:    cfg.CheckUpdates,
		},
	})
	orgshandlers.Register(api, orgshandlers.Deps{Service: deps.OrgMgmt})
	membershandlers.Register(api, membershandlers.Deps{Service: deps.OrgMgmt, EmailEnabled: cfg.SMTP.Enabled()})
	inviteshandlers.Register(api, inviteshandlers.Deps{Service: deps.OrgMgmt})
	roleshandlers.Register(api, roleshandlers.Deps{Service: deps.OrgMgmt})
	apitokenshandlers.Register(api, apitokenshandlers.Deps{Service: deps.OrgMgmt})
	runnershandlers.Register(api, runnershandlers.Deps{Service: deps.RunnerMgmt, Registry: deps.Registry, Requester: deps.Requester})
	runnertokenshandlers.Register(api, runnertokenshandlers.Deps{Service: deps.RunnerMgmt, Users: users})
	taskshandlers.Register(api, taskshandlers.Deps{Service: deps.TaskMgmt, Registry: deps.Registry, Requester: deps.Requester, LogStorageDefault: cfg.LogStorage.Default, RetentionRunsDefault: cfg.RetentionRuns, AuditRetentionDefault: cfg.AuditRetention, Users: users})
	audithandlers.Register(api, audithandlers.Deps{Service: deps.Audit, Users: users})
	notificationshandlers.Register(api, notificationshandlers.Deps{Service: deps.NotifyMgmt})
	checkinshandlers.Register(api, checkinshandlers.Deps{Service: deps.CheckIns})
	usagehandlers.Register(api, usagehandlers.Deps{Service: deps.Usage})
	runshandlers.Register(api, runshandlers.Deps{
		Service:  deps.DispatchMgmt,
		Replay:   deps.LogReplay,
		Search:   deps.LogSearch,
		Registry: deps.Registry,
	})
}
