package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/runwisp/station-backend/internal/app/apiapp"
	"github.com/runwisp/station-backend/internal/platform/buildinfo"
	"github.com/runwisp/station-backend/internal/platform/config"
	applog "github.com/runwisp/station-backend/internal/platform/log"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/providers"
)

const usage = `usage: station [command]

With no command, runs the station.

commands:
  healthcheck              exit 0 if the station on RUNWISP_HTTP_ADDR answers /healthz
  reset-password <email>   set a new random password for a user and print it
  reset-two-factor <email> turn two-factor sign-in off for a user
  set-operator <email>     make a user the station's operator, instead of the current one
  --version                print the version
`

// command runs a one-shot subcommand and returns the process exit code.
func command(args []string, stdout, stderr io.Writer) int {
	switch {
	case args[0] == "--version" || args[0] == "version":
		fmt.Fprintln(stdout, buildinfo.Version)
		return 0
	case args[0] == "healthcheck":
		return healthcheck(stderr)
	case args[0] == "reset-password" && len(args) == 2:
		return withDB(stderr, func(ctx context.Context, db *providers.Database, mx *metrics.Registry) error {
			return resetPassword(ctx, db, mx, args[1], stdout)
		})
	case args[0] == "reset-two-factor" && len(args) == 2:
		return withDB(stderr, func(ctx context.Context, db *providers.Database, mx *metrics.Registry) error {
			if err := apiapp.ResetTwoFactor(ctx, db.Platform, mx, args[1]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "Two-factor sign-in is off for %s. They sign in with their password alone and can turn it on again from the profile page.\n", args[1])
			return nil
		})
	case args[0] == "set-operator" && len(args) == 2:
		return withDB(stderr, func(ctx context.Context, db *providers.Database, mx *metrics.Registry) error {
			if err := apiapp.SetOperator(ctx, db.Platform, mx, args[1]); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "%s is now the station's operator.\n", args[1])
			return nil
		})
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
}

// withDB runs a command against the station's database.
func withDB(stderr io.Writer, run func(context.Context, *providers.Database, *metrics.Registry) error) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	ctx := context.Background()
	db, err := providers.OpenDatabase(ctx, cfg.API.Database, applog.New(cfg.Log))
	if err != nil {
		fmt.Fprintln(stderr, "database:", err)
		return 1
	}
	defer func() { _ = db.Close() }()
	if err := run(ctx, db, metrics.New(metrics.ServiceStation)); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

func resetPassword(ctx context.Context, db *providers.Database, mx *metrics.Registry, email string, stdout io.Writer) error {
	pw, err := apiapp.ResetPassword(ctx, db.Platform, mx, email)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "New password for %s: %s\nAll their sessions were signed out. Change it from the profile page after signing in.\n", email, pw)
	return nil
}

// healthcheck probes the local listener; the distroless image has no shell or
// curl for a container HEALTHCHECK to use instead.
func healthcheck(stderr io.Writer) int {
	addr := os.Getenv("RUNWISP_HTTP_ADDR")
	if addr == "" {
		addr = ":8787"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintln(stderr, "RUNWISP_HTTP_ADDR:", err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(stderr, "healthz:", resp.Status)
		return 1
	}
	return 0
}
