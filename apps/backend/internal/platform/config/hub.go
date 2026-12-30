package config

import (
	"fmt"
	"time"

	"github.com/caarlos0/env/v11"
)

// HubKnobs configures Hub-specific knobs that don't fit the shared sub-structs.
//
// The heartbeat, stats and frame-size knobs are the session parameters each
// welcome hands a daemon. HeartbeatInterval is how often the daemon pings:
// load-bearing behind a reverse proxy, since many close a socket silent for
// 30s or so. HeartbeatTimeout is how long either side waits on a silent peer
// before closing.
type HubKnobs struct {
	// ConnectionTTL is how long a live connection record survives without a
	// heartbeat; the station raises it to twice HeartbeatTimeout if lower.
	ConnectionTTL      time.Duration `env:"RUNWISP_HUB_CONNECTION_TTL"   envDefault:"90s"`
	AuthRequestTimeout time.Duration `env:"RUNWISP_HUB_AUTH_TIMEOUT"     envDefault:"5s"`
	WatchdogInterval   time.Duration `env:"RUNWISP_HUB_WATCHDOG_INTERVAL" envDefault:"2s"`
	SendBufferSize     int           `env:"RUNWISP_HUB_SEND_BUFFER_SIZE" envDefault:"64"`
	HelloTimeout       time.Duration `env:"RUNWISP_HUB_HELLO_TIMEOUT"     envDefault:"10s"`
	// CommandTimeout bounds the wait for a daemon's answer to a command.
	CommandTimeout    time.Duration `env:"RUNWISP_HUB_COMMAND_TIMEOUT"     envDefault:"30s"`
	HeartbeatInterval time.Duration `env:"RUNWISP_HUB_HEARTBEAT_INTERVAL"  envDefault:"15s"`
	HeartbeatTimeout  time.Duration `env:"RUNWISP_HUB_HEARTBEAT_TIMEOUT"   envDefault:"45s"`
	// StatsInterval is how often a daemon reports host stats; 0 turns them off.
	StatsInterval time.Duration `env:"RUNWISP_HUB_STATS_INTERVAL"      envDefault:"30s"`
	// UsageHistory has daemons report what their tasks used, which the station
	// keeps for 13 months.
	UsageHistory  bool `env:"RUNWISP_HUB_USAGE_HISTORY"       envDefault:"true"`
	MaxFrameBytes int  `env:"RUNWISP_HUB_MAX_FRAME_BYTES"     envDefault:"4194304"`
	// CmdAckWait is the dispatch/stop consumers' AckWait, also the spacing
	// between redeliveries of a command the hub failed to deliver. Tests
	// shorten it; production keeps the default.
	CmdAckWait time.Duration `env:"RUNWISP_HUB_CMD_ACK_WAIT" envDefault:"30s"`
}

// HubConfig is the configuration of the hub module. The daemon WS is served on
// the public listener; HTTP supplies the allowed origins and shutdown grace.
type HubConfig struct {
	HTTP HTTPConfig
	Hub  HubKnobs
}

// LoadHub reads HubConfig from the process environment.
func LoadHub() (HubConfig, error) {
	var cfg HubConfig
	if err := env.Parse(&cfg); err != nil {
		return HubConfig{}, fmt.Errorf("config: load hub: %w", err)
	}
	if cfg.Hub.MaxFrameBytes < minMaxFrameBytes {
		return HubConfig{}, fmt.Errorf("config: RUNWISP_HUB_MAX_FRAME_BYTES must be at least %d (the protocol minimum), got %d",
			minMaxFrameBytes, cfg.Hub.MaxFrameBytes)
	}
	// The protocol's minimum interval, and a timeout that leaves room for a
	// ping to arrive.
	if cfg.Hub.HeartbeatInterval < time.Second {
		return HubConfig{}, fmt.Errorf("config: RUNWISP_HUB_HEARTBEAT_INTERVAL must be at least 1s, got %s", cfg.Hub.HeartbeatInterval)
	}
	if cfg.Hub.StatsInterval != 0 && cfg.Hub.StatsInterval < time.Second {
		return HubConfig{}, fmt.Errorf("config: RUNWISP_HUB_STATS_INTERVAL must be 0 (off) or at least 1s, got %s", cfg.Hub.StatsInterval)
	}
	if cfg.Hub.HeartbeatTimeout <= cfg.Hub.HeartbeatInterval {
		return HubConfig{}, fmt.Errorf("config: RUNWISP_HUB_HEARTBEAT_TIMEOUT (%s) must be longer than RUNWISP_HUB_HEARTBEAT_INTERVAL (%s)",
			cfg.Hub.HeartbeatTimeout, cfg.Hub.HeartbeatInterval)
	}
	return cfg, nil
}

// minMaxFrameBytes is the least welcome.maxFrameBytes the protocol allows:
// daemons size their log:lines frames to fit half of it.
const minMaxFrameBytes = 1 << 20

// RegistryTTL is the live connection record's TTL: ConnectionTTL, raised to
// twice HeartbeatTimeout so a daemon pinging on schedule never outlives its
// record.
func (k HubKnobs) RegistryTTL() time.Duration {
	return max(k.ConnectionTTL, 2*k.HeartbeatTimeout)
}
