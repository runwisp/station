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
		return resetPassword(args[1], stdout, stderr)
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
}

func resetPassword(email string, stdout, stderr io.Writer) int {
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
	pw, err := apiapp.ResetPassword(ctx, db.Platform, metrics.New(metrics.ServiceStation), email)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "New password for %s: %s\nAll their sessions were signed out. Change it from the profile page after signing in.\n", email, pw)
	return 0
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
