// Package config loads service configuration from environment variables via
// caarlos0/env. Sub-structs in this file are reused across services.
//
// All env-var names use the RUNWISP_* prefix.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
)

// LogStorageConfig is the deployment default for where execution logs go when
// neither the task nor its org picked a mode (see domain.LogStorage).
type LogStorageConfig struct {
	Default domain.LogStorage `env:"RUNWISP_LOG_STORAGE_DEFAULT" envDefault:"stream"`
}

func (c LogStorageConfig) validate() error {
	if !c.Default.Valid() {
		return fmt.Errorf("config: RUNWISP_LOG_STORAGE_DEFAULT must be archive, stream or runner, got %q", c.Default)
	}
	return nil
}

// StorageConfig configures the log-archive blob store: a file tree under
// DataDir served over signed URLs by the station's own HTTP listener.
type StorageConfig struct {
	// DataDir is the root for stored artifacts. Created on boot if absent.
	DataDir string `env:"RUNWISP_DATA_DIR" envDefault:"runwisp-data"`
	// Secret is the HMAC key signing the blob PUT/GET URLs. Empty = derived
	// from RUNWISP_AUTH_SECRET_KEY (HKDF, storage label), so a single secret
	// suffices; set it for independent rotation.
	Secret string `env:"RUNWISP_STORAGE_SECRET"`
	// PublicBase is the base URL daemons PUT log archives to, when set. Empty
	// (the default): the PUT URLs are path-only and the hub completes each one
	// with the origin that daemon dialled to reach the station (see
	// wsserver.Server.AbsoluteURL), so a daemon on another host uploads to the
	// same address it connected to, with no configuration. The browser's GET
	// URL is origin-relative either way (see internal/platform/fsblob).
	PublicBase string `env:"RUNWISP_STORAGE_BASE_URL"`
	// OrgQuota caps the bytes of logs each org may store, in bytes; 0 (the
	// default) is unlimited. Soft: uploads are refused (507) once an org is at
	// or over it, so one upload may overshoot.
	OrgQuota int64 `env:"RUNWISP_STORAGE_ORG_QUOTA"`
}

// normalizeBaseURL validates an optional public base URL (name is the env var,
// for the error): empty stays empty, anything else must be an absolute http(s)
// URL, returned without a trailing slash so callers can append paths.
func normalizeBaseURL(name, raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("config: %s must be an absolute http:// or https:// URL, got %q", name, raw)
	}
	return raw, nil
}

// IsLoopbackURL reports whether raw's host is localhost or a loopback IP.
func IsLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(h)
	return err == nil && a.IsLoopback()
}

// storageSecretLabel separates the blob signing key from any other use of the
// auth secret when Secret is HKDF-derived.
const storageSecretLabel = "runwisp-storage-v1"

// BlobsDir is the root of the log-archive object tree
// ({orgId}/{yyyy-mm}/{executionId}.log.gz).
func (c StorageConfig) BlobsDir() string {
	return filepath.Join(c.DataDir, "blobs")
}

// SigningKey resolves the blob HMAC key: explicit Secret wins, otherwise it is
// HKDF-derived from authSecret. An empty authSecret with no Secret is a hard
// error: storage cannot sign URLs blind.
func (c StorageConfig) SigningKey(authSecret string) ([]byte, error) {
	if c.Secret != "" {
		return []byte(c.Secret), nil
	}
	if authSecret == "" {
		return nil, errors.New("config: storage needs RUNWISP_STORAGE_SECRET or RUNWISP_AUTH_SECRET_KEY")
	}
	return secretbox.DeriveKey([]byte(authSecret), storageSecretLabel)
}

// DatabaseConfig selects station's Postgres. URL is required; the database
// must use the C collation and UTF8 (pgdb.CheckDatabase), and the role needs
// CREATE on it.
//
// MaxConns caps the connections the org-data pool opens (the platform pool
// adds 8 more, migrations a few at boot); the server's max_connections must
// be above the total.
type DatabaseConfig struct {
	URL      string `env:"RUNWISP_DATABASE_URL"`
	MaxConns int    `env:"RUNWISP_DATABASE_MAX_CONNS" envDefault:"32"`
}

func (c DatabaseConfig) validate() error {
	if c.URL == "" {
		return errors.New("config: RUNWISP_DATABASE_URL is required (postgres://user:pass@host/db)")
	}
	if c.MaxConns < 1 {
		return fmt.Errorf("config: RUNWISP_DATABASE_MAX_CONNS must be at least 1, got %d", c.MaxConns)
	}
	return nil
}

// LogConfig configures the slog logger built by internal/platform/log.New.
type LogConfig struct {
	Format string `env:"RUNWISP_LOG_FORMAT" envDefault:"text"`
	Level  string `env:"RUNWISP_LOG_LEVEL"  envDefault:"info"`
	// Service is the "service" attribute on every log line; set by main.
	Service string
}

// MetricsServerConfig configures the ops listener serving /healthz, /readyz
// and /metrics. It binds loopback by default so the internal telemetry
// /metrics exposes never faces the public port.
type MetricsServerConfig struct {
	Addr          string        `env:"RUNWISP_METRICS_ADDR"           envDefault:"127.0.0.1:9787"`
	ReadTimeout   time.Duration `env:"RUNWISP_METRICS_READ_TIMEOUT"   envDefault:"5s"`
	ShutdownGrace time.Duration `env:"RUNWISP_METRICS_SHUTDOWN_GRACE" envDefault:"5s"`
}

// HTTPConfig configures the public listener: dashboard, REST, SSE, the
// daemon WS and the log-archive blob store, all on one port.
type HTTPConfig struct {
	Addr          string        `env:"RUNWISP_HTTP_ADDR"           envDefault:":8787"`
	ReadTimeout   time.Duration `env:"RUNWISP_HTTP_READ_TIMEOUT"   envDefault:"30s"`
	WriteTimeout  time.Duration `env:"RUNWISP_HTTP_WRITE_TIMEOUT"  envDefault:"30s"`
	IdleTimeout   time.Duration `env:"RUNWISP_HTTP_IDLE_TIMEOUT"   envDefault:"120s"`
	ShutdownGrace time.Duration `env:"RUNWISP_HTTP_SHUTDOWN_GRACE" envDefault:"15s"`
	// TrustedProxies lists CIDRs (bare IPs allowed) of fronting proxies whose
	// X-Forwarded-For / X-Real-IP headers may be believed. Empty (the default)
	// means forwarding headers are ignored: required so a direct client can't
	// rotate forged XFF values past the per-IP rate limits.
	TrustedProxies []string `env:"RUNWISP_HTTP_TRUSTED_PROXIES" envSeparator:","`
	// RateLimitDisabled turns off the per-IP limits on the unauthenticated
	// auth/runner-sync routes. For test harnesses only, never in production.
	RateLimitDisabled bool `env:"RUNWISP_HTTP_RATELIMIT_DISABLED"`
}

// TrustedProxyPrefixes parses TrustedProxies into prefixes; a bare IP becomes
// a single-address prefix. Errors name the offending entry so a typo fails
// service startup instead of silently mistrusting the ingress.
func (c HTTPConfig) TrustedProxyPrefixes() ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(c.TrustedProxies))
	for _, s := range c.TrustedProxies {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			prefixes = append(prefixes, p)
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("config: trusted proxy %q is not a CIDR or IP", s)
		}
		prefixes = append(prefixes, netip.PrefixFrom(a, a.BitLen()))
	}
	return prefixes, nil
}

// SMTPConfig configures the stdlib net/smtp sender used by magiclink.
//
// An empty Host means email delivery is disabled. Devs running mailhog set
// RUNWISP_SMTP_HOST=127.0.0.1 and RUNWISP_SMTP_PORT=1025 explicitly.
type SMTPConfig struct {
	Host string `env:"RUNWISP_SMTP_HOST"`
	Port int    `env:"RUNWISP_SMTP_PORT"     envDefault:"587"`
	// TLS is starttls, implicit (TLS from the first byte), or none for a relay
	// that speaks plaintext. Empty (the default) picks implicit on port 465 and
	// starttls on any other port. STARTTLS is required
	// unless it is explicitly disabled or the relay is on loopback: falling
	// back silently would let a network attacker read sign-in and password-reset
	// links.
	TLS      string `env:"RUNWISP_SMTP_TLS"`
	Username string `env:"RUNWISP_SMTP_USERNAME"`
	Password string `env:"RUNWISP_SMTP_PASSWORD"`
	// From is required with Host: no default, since a made-up sender domain
	// fails SPF/DMARC at the recipient and the mail silently lands in spam.
	From string `env:"RUNWISP_SMTP_FROM"`
}

// Enabled reports whether SMTP delivery is configured.
func (c SMTPConfig) Enabled() bool { return c.Host != "" }

// validate rejects an unknown TLS mode at startup rather than falling back to
// an unexpected transport, and a relay with no sender address.
func (c SMTPConfig) validate() error {
	if c.Enabled() && strings.TrimSpace(c.From) == "" {
		return errors.New("config: RUNWISP_SMTP_HOST is set but RUNWISP_SMTP_FROM is empty (set the address emails are sent from)")
	}
	switch strings.ToLower(strings.TrimSpace(c.TLS)) {
	case "", "starttls", "implicit", "none":
		return nil
	default:
		return fmt.Errorf("config: RUNWISP_SMTP_TLS must be starttls, implicit or none, got %q", c.TLS)
	}
}

// SignupMode controls the public POST /auth/signup endpoint.
type SignupMode string

const (
	// SignupOpen allows any well-formed signup request.
	SignupOpen SignupMode = "open"
	// SignupInviteOnly allows signup only when the user table is empty
	// (first-user bootstrap) or when a valid invite token is supplied.
	SignupInviteOnly SignupMode = "invite-only"
	// SignupDisabled rejects every signup request.
	SignupDisabled SignupMode = "disabled"
)

// AccessConfig governs whether public signup is allowed and whether a
// freshly-signed-up user must verify their email before the system treats
// them as a real user. Both knobs default to "auto"; see (AccessConfig).Resolve.
type AccessConfig struct {
	RequireEmailVerification string `env:"RUNWISP_REQUIRE_EMAIL_VERIFICATION" envDefault:"auto"`
	SignupMode               string `env:"RUNWISP_SIGNUP_MODE"                envDefault:"auto"`
	// SetupToken pins the first account's setup token (dev and automation
	// that create it unattended); empty draws a random one each boot.
	SetupToken string `env:"RUNWISP_SETUP_TOKEN"`
	// OrgsPerUser caps the orgs one user may own when creating another; 0
	// lifts the cap. Every org gets its own share of the per-org limits.
	OrgsPerUser int `env:"RUNWISP_ORGS_PER_USER" envDefault:"1"`
}

// NotifyConfig configures the notification subsystem's secret-at-rest store.
//
// SecretKey, when set, must be base64-encoded 32 bytes (AES-256). It encrypts
// notifier credentials (webhook URLs, bot tokens, SMTP passwords) in the
// per-org DB. When empty, the key is derived from RUNWISP_AUTH_SECRET_KEY via
// HKDF with a notify-specific label, giving key separation without a second
// required secret: operators who want independent rotation set this.
//
// SendmailPath enables the sendmail notifier channel by naming the MTA binary
// (e.g. /usr/sbin/sendmail) the scheduler pipes messages into. Empty disables
// the channel: it runs a binary on the Station host, so it is the operator's
// call, not an org admin's.
type NotifyConfig struct {
	SecretKey    string `env:"RUNWISP_NOTIFY_SECRET_KEY"`
	SendmailPath string `env:"RUNWISP_NOTIFY_SENDMAIL_PATH"`
	// AllowPrivate lets notifier channels reach loopback/private/link-local
	// addresses (a LAN ntfy or Gotify). Off by default: any org admin can
	// configure a channel URL.
	AllowPrivate bool `env:"RUNWISP_NOTIFY_ALLOW_PRIVATE"`
	// MailDomains lets email channels that send through the station's own
	// mail (the RUNWISP_SMTP_* relay or sendmail) reach any address in these
	// domains. Otherwise they reach only the verified addresses of the
	// org's members: any org admin sets the recipients.
	MailDomains []string `env:"RUNWISP_NOTIFY_MAIL_DOMAINS" envSeparator:","`
}

