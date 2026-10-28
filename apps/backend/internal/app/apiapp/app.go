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
	trustedProxies, err := cfg.HTTP.TrustedProxyPrefixes()
	if err != nil {
		return err
	}
	var rateLimiter httpx.RateLimiter
	if cfg.HTTP.RateLimitDisabled {
		logger.Warn("per-IP rate limiting DISABLED (RUNWISP_HTTP_RATELIMIT_DISABLED), test harnesses only")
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
	authService.SetPasswordLimiter(rateLimiter)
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
		if authService.OIDCInfo().NeedsLicense {
			logger.Warn(authsvc.OIDCPausedLog, "issuer", cfg.OIDC.Issuer)
		}
	}
	setupBase := in.DashURL.Get()
	if setupBase == "" {
		setupBase = httpx.DisplayURL(cfg.HTTP.Addr)
	}
	// Not fatal: without the link the first signup is refused until a restart
	// can count the users, which beats keeping the API down.
	if setupLink, err := authService.ArmSetup(ctx, setupBase, cfg.Access.SetupToken); err != nil {
		logger.Warn("could not check for a first account; no setup link this boot", "err", err)
	} else if setupLink != "" {
		logger.Warn("no account exists yet; open this link to create the first (owner) account", "url", setupLink)
	}

	notifyBox, err := cfg.Notify.BuildSecretBox(cfg.Auth.SecretKey)
	if err != nil {
		return fmt.Errorf("notify secret box: %w", err)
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
		cfg.Auth,
		in.DashURL,
		logger,
	)

	orgService.SetPasswordLimiter(rateLimiter)
	orgService.SetOrgsPerUser(cfg.Access.OrgsPerUser)
	if cfg.OIDC.Enabled() {
		orgService.SetSSOTokenWindow(time.Duration(cfg.OIDC.APITokenDays) * 24 * time.Hour)
	}

