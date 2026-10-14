package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

// SchedulerConfig is the configuration of the scheduler module.
type SchedulerConfig struct {
	// DisconnectGrace is how long a runner gets to re-establish its WS after
	// a disconnect before its in-flight executions are terminalized as
	// crashed/connection-lost. Covers station restarts, daemon reconnects and
	// transient network blips: the daemon keeps running tasks across reconnects and
	// reports their real terminals once back. 0 = crash immediately.
	DisconnectGrace time.Duration `env:"RUNWISP_SCHED_DISCONNECT_GRACE" envDefault:"30s"`

	// WorkerClaimMax is how many due orgs one tick leases and processes per
	// pass. The orgs are processed concurrently (one goroutine each), so this
	// also bounds the worker's org-DB fan-out. Default 1 preserves the
	// historical one-org-at-a-time behavior; raise it on a busy multi-org
	// station so a slow org can't head-of-line-block the rest of a backlog.
	// Keep it well under the wake lease so a batch finishes before its lease
	// lapses.
	WorkerClaimMax int `env:"RUNWISP_SCHED_WORKER_CLAIM_MAX" envDefault:"1"`

	// RetentionRuns is how many executions a task keeps when it sets no
	// retention of its own; older ones go to the trash as new ones start.
	// 0 keeps everything.
	RetentionRuns int `env:"RUNWISP_RETENTION_RUNS" envDefault:"1000"`

	// Notify + AuthSecretKey resolve the notifier-credential encryption box used
	// by the notification delivery consumer. The scheduler module reads the
	// same RUNWISP_NOTIFY_SECRET_KEY (or RUNWISP_AUTH_SECRET_KEY, when the key
	// is HKDF-derived) that the api module uses to seal the credentials, and
	// opens them with it. AuthSecretKey is optional here because the scheduler
	// only needs it for this: absent and with no notify key, secret-bearing
	// channels are disabled.
	Notify        NotifyConfig
	AuthSecretKey string `env:"RUNWISP_AUTH_SECRET_KEY"`

	// SMTP is the instance's own relay; email notification channels without a
	// server of their own send through it.
	SMTP SMTPConfig

	// CheckUpdates gates the update check and the usage ping it carries
	// (internal/platform/update). On by default.
	CheckUpdates bool `env:"RUNWISP_CHECK_UPDATES" envDefault:"true"`

	// LicenseKey is the license key (rwlic_…, scheduler/licensing), leased
	// from LicenseServer. Empty uses the key set from the dashboard, if any,
	// else runs as Community: free, with no limit on machines or users.
	LicenseKey string `env:"RUNWISP_LICENSE_KEY"`
	// LicenseServer leases online keys. Only an installation with an online
	// key ever contacts it.
	LicenseServer string `env:"RUNWISP_LICENSE_SERVER" envDefault:"https://license.runwisp.com"`

	// LogStorage is the fallback dispatch applies when neither the task nor
	// its org picked a log storage mode.
	LogStorage LogStorageConfig
}

// LoadScheduler reads SchedulerConfig from the process environment.
func LoadScheduler() (SchedulerConfig, error) {
	var cfg SchedulerConfig
	var err error
	if err = env.Parse(&cfg); err != nil {
		return SchedulerConfig{}, fmt.Errorf("config: load scheduler: %w", err)
	}
	if err := cfg.LogStorage.validate(); err != nil {
		return SchedulerConfig{}, err
	}
	if cfg.RetentionRuns < 0 {
		return SchedulerConfig{}, fmt.Errorf("config: RUNWISP_RETENTION_RUNS must be 0 (off) or more, got %d", cfg.RetentionRuns)
	}
	if err := cfg.SMTP.validate(); err != nil {
		return SchedulerConfig{}, err
	}
	return cfg, nil
}
