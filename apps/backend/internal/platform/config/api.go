package config

import (
	"errors"
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

// APIConfig is the configuration of the api module.
type APIConfig struct {
	Storage    StorageConfig
	LogStorage LogStorageConfig
	Database   DatabaseConfig
	HTTP       HTTPConfig
	SMTP       SMTPConfig
	Auth       AuthConfig
	Access     AccessConfig
	Notify     NotifyConfig
	OIDC       OIDCConfig

	// DashURL is the public dashboard base URL: the origin in emailed and
	// notification links. Optional: unset, the station learns it from an
	// owner's sign-in (internal/platform/dashurl). Daemons don't need it (see
	// StorageConfig.PublicBase).
	DashURL string `env:"RUNWISP_DASH_URL"`

	// AuditRetention is how long audit log events are kept; 0 keeps them.
	AuditRetention time.Duration `env:"RUNWISP_AUDIT_RETENTION" envDefault:"2160h"`

	// CheckUpdates reports whether the update check is on, for the dashboard.
	// Not read from the environment: the host sets it from
	// SchedulerConfig.CheckUpdates, since the scheduler runs the check.
	CheckUpdates bool `env:"-"`

	// RetentionRuns is the station's default run retention, shown next to the
	// org override. Not read from the environment: the host copies
	// SchedulerConfig.RetentionRuns, since the scheduler applies it.
	RetentionRuns int `env:"-"`
}

// LoadAPI reads APIConfig from the process environment.
func LoadAPI() (APIConfig, error) {
	var cfg APIConfig
	var err error
	if err = env.Parse(&cfg); err != nil {
		return APIConfig{}, fmt.Errorf("config: load api: %w", err)
	}
	if cfg.DashURL, err = normalizeBaseURL("RUNWISP_DASH_URL", cfg.DashURL); err != nil {
		return APIConfig{}, err
	}
	if cfg.Storage.PublicBase, err = normalizeBaseURL("RUNWISP_STORAGE_BASE_URL", cfg.Storage.PublicBase); err != nil {
		return APIConfig{}, err
	}
	if len(cfg.Auth.SecretKey) < 32 {
		// It signs sessions and archive URLs and derives the notifier key.
		return APIConfig{}, errors.New("config: RUNWISP_AUTH_SECRET_KEY must be at least 32 bytes (generate one with: openssl rand -hex 32)")
	}
	cfg.OIDC.normalize()
	if err := cfg.OIDC.validate(); err != nil {
		return APIConfig{}, err
	}
	if err := cfg.Auth.validate(); err != nil {
		return APIConfig{}, err
	}
	if err := cfg.SMTP.validate(); err != nil {
		return APIConfig{}, err
	}
	if err := cfg.LogStorage.validate(); err != nil {
		return APIConfig{}, err
	}
	if err := cfg.Database.validate(); err != nil {
		return APIConfig{}, err
	}
	if cfg.AuditRetention < 0 {
		return APIConfig{}, fmt.Errorf("config: RUNWISP_AUDIT_RETENTION must be 0 (keep) or more, got %s", cfg.AuditRetention)
	}
	return cfg, nil
}
