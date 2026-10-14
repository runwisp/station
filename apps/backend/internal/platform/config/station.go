package config

import (
	"fmt"

	"github.com/caarlos0/env/v11"
)

// Config is the station's full configuration: one sub-config per module, the
// logger and the ops listener.
type Config struct {
	API       APIConfig
	Scheduler SchedulerConfig
	Hub       HubConfig
	Log       LogConfig
	Ops       MetricsServerConfig
}

// Load reads Config from the process environment.
func Load() (Config, error) {
	var (
		cfg Config
		err error
	)
	if cfg.API, err = LoadAPI(); err != nil {
		return Config{}, err
	}
	if cfg.Scheduler, err = LoadScheduler(); err != nil {
		return Config{}, err
	}
	if cfg.Hub, err = LoadHub(); err != nil {
		return Config{}, err
	}
	cfg.Log.Service = "station"
	if err := env.Parse(&cfg.Log); err != nil {
		return Config{}, fmt.Errorf("config: load log: %w", err)
	}
	if err := env.Parse(&cfg.Ops); err != nil {
		return Config{}, fmt.Errorf("config: load ops listener: %w", err)
	}
	return cfg, nil
}
