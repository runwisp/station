// Package apiapp is the api module's composition root: it wires auth, the
// per-org management services, the runner-auth responder, the
// service-reconcile consumer, the SSE brokers, and the HTTP router against
// already-opened provider ports, then serves the public listener until ctx is
// done.
package apiapp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/app/appstate"
	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/auth/oidc"
	"github.com/runwisp/station-backend/internal/auth/session"
	"github.com/runwisp/station-backend/internal/core"
	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/logindex/bloomshard"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
	"github.com/runwisp/station-backend/internal/platform/providers"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/update"
	"github.com/runwisp/station-backend/internal/platform/webui"
	"github.com/runwisp/station-backend/internal/services/api/auditlog"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
	"github.com/runwisp/station-backend/internal/services/api/instancemgmt"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
	"github.com/runwisp/station-backend/internal/services/api/logsearch"
	"github.com/runwisp/station-backend/internal/services/api/notifymgmt"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
	"github.com/runwisp/station-backend/internal/services/api/router"
	"github.com/runwisp/station-backend/internal/services/api/runnerauth"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
	"github.com/runwisp/station-backend/internal/services/api/servicereconcile"
	"github.com/runwisp/station-backend/internal/services/api/sse"
	"github.com/runwisp/station-backend/internal/services/api/taskmgmt"
	"github.com/runwisp/station-backend/internal/services/api/usagemgmt"
)

// Infra is the set of already-opened provider ports API consumes. The host owns
// their lifecycle and closes them.
type Infra struct {
	Metrics     *metrics.Registry
	Stores      appstate.APIStores
	MQ          *providers.Messaging
	Storage     *providers.Storage
	PlatformDB  *sql.DB
	OrgOpener   core.OrgDBOpener
	Provisioner core.OrgProvisioner
	// DashURL is the dashboard origin for emailed links, learned from owner
	// sign-ins unless RUNWISP_DASH_URL pins it.
	DashURL *dashurl.URL
	// License unlocks the licensed features and backs GET /api/v1/license.
	License core.License
	// LogIndex decides which orgs' stored logs are searchable through the
	// index; nil allows every org.
	LogIndex core.LogIndexGate
	// Updates is the update check, whose newest release /me reports; nil
	// while it's off.
	Updates *update.Checker

	// HubWS, when non-nil, is the hub's daemon WS handler, mounted at HubWSPath
	// on this server so one port serves dashboard, REST, SSE and the daemon
	// socket.
	HubWS     http.Handler
	HubWSPath string
}

// Run assembles API against in and serves until ctx is done.
func Run(ctx context.Context, logger *slog.Logger, cfg config.APIConfig, in Infra) error {
	mx := in.Metrics
	sessions := in.Stores.Sessions
	idemp := in.Stores.Idempotency
	runnerAuthCache := in.Stores.RunnerAuthCache
	urlIssuer := in.Storage.Store

	repo := platformrepo.New(in.PlatformDB, mx)
	clock := timex.System()

	sender := magiclink.NewSender(repo, cfg.SMTP, cfg.Auth, clock)
	trustedProxies, err := httpx.ParseTrustedProxies(cfg.HTTP.TrustedProxies, clock)
	if err != nil {
		return err
	}
	var rateLimiter httpx.RateLimiter
	if cfg.HTTP.RateLimitDisabled {
		logger.Warn("per-IP rate limiting DISABLED (RUNWISP_HTTP_RATELIMIT_DISABLED), test harnesses only; per-account password limits stay on")
	} else {
		rateLimiter = in.Stores.RateLimiter
	}

	smtpEnabled := cfg.SMTP.Enabled()
	requireVerify, signupMode, err := cfg.Access.Resolve(smtpEnabled)
	if err != nil {
		return fmt.Errorf("access policy: %w", err)
	}
	access := authsvc.AccessPolicy{
		RequireEmailVerification: requireVerify,
		SignupMode:               signupMode,
		SMTPEnabled:              smtpEnabled,
	}
	if !smtpEnabled {
		logger.Warn("email delivery disabled (RUNWISP_SMTP_HOST empty); email verification not enforced",
			"signupMode", string(signupMode),
		)
	} else {
		logger.Info("email delivery enabled",
			"smtpHost", cfg.SMTP.Host,
			"requireEmailVerification", requireVerify,
			"signupMode", string(signupMode),
		)
	}
	authService := authsvc.New(repo, sessions, sender, clock, cfg.Auth, in.DashURL, access)
	authService.SetPasswordLimiter(in.Stores.RateLimiter)
	if cfg.OIDC.Enabled() {
		provider, err := oidc.New(ctx, cfg.OIDC, cfg.Auth.SecretKey, clock, logger)
		if err != nil {
			return fmt.Errorf("single sign-on: %w", err)
		}
		authService.EnableOIDC(authsvc.OIDCDeps{
			Provider: provider,
			Users:    repo,
			// The session table's single sign-on columns; the same rows
			// sessions reads, so its Lookup reports when each is due.
			Sessions:   session.NewDBStore(platformsqlc.New(in.PlatformDB), nil),
			Logger:     logger,
			Enterprise: oidc.EnterpriseIssuer(cfg.OIDC.Issuer),
			License:    in.License,
		})
		logger.Info("single sign-on enabled", "issuer", cfg.OIDC.Issuer, "passwordLogin", !cfg.OIDC.Only)
		if authService.OIDCInfo(ctx).NeedsLicense {
			logger.Warn(authsvc.OIDCPausedLog, "issuer", cfg.OIDC.Issuer)
		}
	}
	setupBase := in.DashURL.Get()
	if setupBase == "" {
		setupBase = httpx.DisplayURL(cfg.HTTP.Addr)
	}
	// Not fatal: only the link's log line is lost, and the link itself is the
	// same at every boot.
	setupToken, err := cfg.Access.ResolveSetupToken(cfg.Auth.SecretKey)
	if err != nil {
		return fmt.Errorf("setup token: %w", err)
	}
	if setupLink, err := authService.ArmSetup(ctx, setupBase, setupToken); err != nil {
		logger.Warn("could not check for a first account; no setup link this boot", "err", err)
	} else if setupLink != "" {
		logger.Warn("no account exists yet; open this link to create the first (owner) account", "url", setupLink)
	}

	notifyBox, err := cfg.Notify.BuildSecretBox(cfg.Auth.SecretKey)
	if err != nil {
		return fmt.Errorf("notify secret box: %w", err)
	}
	runnerKeys, err := config.RunnerKeyBox(cfg.Auth.SecretKey)
	if err != nil {
		return fmt.Errorf("runner key box: %w", err)
	}
	secrets, err := config.SecretsBox(cfg.Auth.SecretKey)
	if err != nil {
		return fmt.Errorf("secrets box: %w", err)
	}
	notifySender := notifyx.NewSender(cfg.Notify.SendmailPath, cfg.Notify.AllowPrivate, cfg.SMTP)
	notifySender.SetMailPolicy(cfg.Notify.MailDomains, repo.IsVerifiedMemberEmail)
	notifyService := notifymgmt.New(orgrepo.NewFor[notifymgmt.Repo](in.OrgOpener, mx), notifyBox, notifySender, clock)

	orgService := orgmgmt.New(
		orgmgmt.NewAdapter(repo),
		sessions,
		sender,
		// A new org also starts with an in-app channel and a failure route.
		core.OrgProvisioners{in.Provisioner, notifyService},
		in.MQ.Publisher,
		clock,
		in.DashURL,
		logger,
	)

	orgService.SetPasswordLimiter(in.Stores.RateLimiter)
	orgService.SetOrgsPerUser(cfg.Access.OrgsPerUser)
	if cfg.OIDC.Enabled() {
		orgService.SetSSOTokenWindow(time.Duration(cfg.OIDC.APITokenDays) * 24 * time.Hour)
	}

	eventsPub := in.MQ.Publisher
	// bus is the transport-neutral consume side; every API consumer takes a core
	// port (Subscriber here, Replier at the runner-auth responder) instead of
	// the concrete driver.
	bus := in.MQ.Subscriber
	liveRegistry := in.Stores.LiveRegistry
	runnerService := runnermgmt.New(orgrepo.NewFor[runnermgmt.Repo](in.OrgOpener, mx), eventsPub, liveRegistry, liveRegistry, runnerAuthCache, in.Stores.Wake, clock)
	runnerService.SetTokenKeys(runnerKeys)
	taskService := taskmgmt.New(orgrepo.NewFor[taskmgmt.Repo](in.OrgOpener, mx), eventsPub, in.Stores.Wake, liveRegistry, clock, logger)
	// Every management service records its changes in the audit log (licensed only).
	audit := auditlog.New(orgrepo.NewFor[auditlog.Repo](in.OrgOpener, mx), in.License, cfg.AuditRetention, clock, logger)
	orgService.SetAudit(audit)
	orgService.SetLicense(in.License)
	runnerService.SetAudit(audit)
	runnerService.SetFleet(liveRegistry)
	taskService.SetAudit(audit)
	taskService.SetSecrets(secrets)
	runnerService.SetSecrets(secrets)
	archives := logobject.Archives{Deleter: in.Storage.Deleter, Lister: in.Storage.Store, Logger: logger}
	runnerService.SetArchives(archives)
	taskService.SetArchives(archives)
	taskService.SetDefaultLogStorage(cfg.LogStorage.Default)
	notifyService.SetAudit(audit)
	checkInService := checkinmgmt.New(orgrepo.NewFor[checkinmgmt.Repo](in.OrgOpener, mx), in.MQ.QueuePublisher, in.Stores.Wake, clock, logger)
	checkInService.SetAudit(audit)
	notifyService.SetAllowPrivate(cfg.Notify.AllowPrivate)
	notifyService.SetTestLimiter(rateLimiter)
	dispatchService := dispatchmgmt.New(dispatchmgmt.Deps{
		Repo:              orgrepo.NewFor[dispatchmgmt.Repo](in.OrgOpener, mx),
		Publisher:         dispatchmgmt.NewCmdPublisher(in.MQ.QueuePublisher),
		Events:            eventsPub,
		URLIssuer:         urlIssuer,
		DefaultLogStorage: cfg.LogStorage.Default,
		Wake:              in.Stores.Wake,
		Clock:             clock,
		Audit:             audit,
		Live:              liveRegistry,
		Logger:            logger,
	})

	authResponder := runnerauth.New(runnerauth.Deps{
		Repo:      orgrepo.NewFor[runnerauth.TokenRepo](in.OrgOpener, mx),
		TokenKeys: runnerKeys,
		Cache:     runnerAuthCache,
		Publisher: eventsPub,
		Clock:     clock,
		Logger:    logger,
	})
	if err := authResponder.Subscribe(ctx, in.MQ.Replier, "api"); err != nil {
		return fmt.Errorf("runnerauth subscribe: %w", err)
	}
	if err := authResponder.SubscribeOrgDeleted(ctx, bus); err != nil {
		return fmt.Errorf("runnerauth org deleted subscribe: %w", err)
	}
	logger.Info("runner-auth responder live", "topic", "req.runner.auth")
	if err := taskService.SubscribeRunnerSync(ctx, in.MQ.Replier, "api", logger); err != nil {
		return fmt.Errorf("api: subscribe runner sync: %w", err)
	}
	if err := dispatchService.SubscribeUploads(ctx, in.MQ.Replier, "api", logger); err != nil {
		return fmt.Errorf("log uploads subscribe: %w", err)
	}
	usageService := usagemgmt.New(usagemgmt.Deps{
		Repo:      orgrepo.NewFor[usagemgmt.Repo](in.OrgOpener, mx),
		Requester: in.MQ.Requester,
		Live:      liveRegistry,
		Clock:     clock,
		Logger:    logger,
	})
	if err := usageService.SubscribeReports(ctx, in.MQ.Replier, "api"); err != nil {
		return fmt.Errorf("usage reports subscribe: %w", err)
	}
	if err := usageService.SubscribeFinished(ctx, bus, "api"); err != nil {
		return fmt.Errorf("usage finished runs subscribe: %w", err)
	}

	// Re-declare an org's always-on services whenever their runner reconnects
	// (the daemon may have restarted and lost its in-memory task registry).
	// Services are API-declared; the scheduler never touches them.
	serviceReconciler := servicereconcile.New(in.MQ.Consumers, taskService, logger)
	go func() {
		if err := serviceReconciler.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("service-reconcile consumer exited", "err", err)
		}
	}()

	sseBroker := sse.NewBroker(bus, logger)
	if err := sseBroker.Start(ctx); err != nil {
		return fmt.Errorf("sse broker: %w", err)
	}
	logReplay := logreplay.New(logreplay.Deps{
		Publisher: eventsPub,
		Bus:       bus,
		Live:      liveRegistry,
		Runs:      dispatchService,
		Logger:    logger,
	})
	logSearch := logsearch.New(logsearch.Deps{
		Publisher: eventsPub,
		Bus:       bus,
		Live:      liveRegistry,
		Runs:      dispatchService,
		Fleet:     liveRegistry,
		Store:     logsearch.NewAdapter(in.OrgOpener, mx),
		Gate:      in.LogIndex,
		Blobs:     urlIssuer,
		Index:     &bloomshard.Index{},
		Slot:      dispatchService.SearchSlot,
		Clock:     clock,
		Logger:    logger,
	})
	logSearchSSEHandler := sse.NewSearchHandler(logger, logSearch.SearchRunners, logSearch.SearchIndex)
	sseHandler := sse.NewHandler(sse.HandlerDeps{
		Broker:    sseBroker,
		Publisher: eventsPub,
		Replay:    logReplay,
		Updates:   bus,
		Status:    dispatchService,
		ExecTasks: dispatchService,
		Runs:      dispatchService,
		Logger:    logger,
	})
	logger.Info("sse log-stream broker live")

	inboxBroker := sse.NewInboxBroker(bus, logger)
	if err := inboxBroker.Start(ctx); err != nil {
		return fmt.Errorf("sse inbox broker: %w", err)
	}
	inboxSSEHandler := sse.NewInboxHandler(inboxBroker, notifyService.UnreadCount, logger)
	logger.Info("sse notification-inbox broker live")

	serviceStatusBroker := sse.NewServiceStatusBroker(bus, logger)
	if err := serviceStatusBroker.Start(ctx); err != nil {
		return fmt.Errorf("sse service-status broker: %w", err)
	}
	serviceStatusSSEHandler := sse.NewServiceStatusHandler(serviceStatusBroker, taskService, logger)
	logger.Info("sse service-status broker live")

	deps := router.Deps{
		Logger:                  logger,
		Sessions:                sessions,
		APITokens:               orgService,
		Idempotency:             idemp,
		Auth:                    authService,
		OrgMgmt:                 orgService,
		RunnerMgmt:              runnerService,
		TaskMgmt:                taskService,
		DispatchMgmt:            dispatchService,
		NotifyMgmt:              notifyService,
		CheckIns:                checkInService,
		Usage:                   usageService,
		Audit:                   audit,
		LogReplay:               logReplay,
		LogSearch:               logSearch,
		SSEHandler:              sseHandler,
		InboxSSEHandler:         inboxSSEHandler,
		ServiceStatusSSEHandler: serviceStatusSSEHandler,
		LogSearchSSEHandler:     logSearchSSEHandler,
		Streams:                 ctx,
		Metrics:                 mx,
		RateLimiter:             rateLimiter,
		TrustedProxies:          trustedProxies,
		Registry:                liveRegistry,
		Requester:               in.MQ.Requester,
		License:                 in.License,
		InstallationOperator:    repo.InstallationOperator,
		PublicURL:               in.DashURL.Get,
		LatestVersion:           in.Updates.Latest,
		Instance:                instancemgmt.New(repo, instancemgmt.NewRunners(in.OrgOpener, mx)),
		LiveMachines:            liveRegistry,
	}
	mux, _ := router.New(deps, cfg)

	// The daemon WS sits ahead of the router and its limiter, yet every
	// upgrade costs a runner-token lookup before it is authenticated. Per
	// IP and generous: a whole fleet behind one NAT reconnects through it
	// after a station restart.
	if in.HubWS != nil && rateLimiter != nil {
		in.HubWS = httpx.RateLimitByPath(rateLimiter, httpx.ClientIPResolver(trustedProxies, logger), []httpx.RateLimitRule{
			{Path: in.HubWSPath, Bucket: "hubws", Limit: rlHubWSPerMin, Window: time.Minute},
		}, logger)(in.HubWS)
	}

	root := rootHandler(mux, in, trustedProxies, logger)

	srv := &http.Server{
		Addr:         cfg.HTTP.Addr,
		Handler:      root,
		ReadTimeout:  cfg.HTTP.ReadTimeout,
		WriteTimeout: cfg.HTTP.WriteTimeout,
		IdleTimeout:  cfg.HTTP.IdleTimeout,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	logger.Info("api listening", "addr", cfg.HTTP.Addr)

	select {
	case <-ctx.Done():
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("listen: %w", err)
		}
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownGrace)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	logger.Info("api stopped")
	return nil
}

// rlHubWSPerMin caps daemon WS upgrades per client IP per minute.
const rlHubWSPerMin = 600

// rootHandler is what the public listener serves: the API router, the
// dashboard on every path the router doesn't own, and whatever the host asked
// to share the port with it (the daemon WS, the blob store).
//
// The storage and WS handlers sit on a parent mux AHEAD of the router, so they
// bypass its middleware: idempotency, rate limits and session auth must never
// touch a daemon upgrade or a signed-URL PUT. Neither do the api server's 30s
// timeouts: net/http clears the conn deadlines on Hijack (the WS upgrade), and
// fsblob and the SSE handlers clear their own via ResponseController.
func rootHandler(api chi.Router, in Infra, trusted *httpx.TrustedProxies, logger *slog.Logger) http.Handler {
	// Any path the API router doesn't own (static assets, client-side routes)
	// falls through chi's NotFound to the SPA, so the whole product is one
	// origin on one port: same-origin cookies, no CORS.
	isHTTPS := func(r *http.Request) bool { return httpx.IsHTTPS(trusted, r) }
	api.NotFound(webui.Handler().ServeHTTP)
	if webui.Bundled() {
		logger.Info("dashboard UI mounted", "path", "/")
	} else {
		logger.Warn("dashboard not bundled (build with: moon run backend:build-ui)")
	}
	blobStore := in.Storage != nil && in.Storage.Handler != nil
	if !blobStore && in.HubWS == nil {
		return webui.SecurityHeaders(api, isHTTPS)
	}
	parent := http.NewServeMux()
	if blobStore {
		// The signed PUT/GET log-archive handler.
		parent.Handle(in.Storage.PathPrefix, in.Storage.Handler)
	}
	if in.HubWS != nil {
		parent.Handle(in.HubWSPath, in.HubWS)
		logger.Info("hub websocket mounted", "path", in.HubWSPath)
	}
	parent.Handle("/", api)
	return webui.SecurityHeaders(parent, isHTTPS)
}
