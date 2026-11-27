// Package update is Station's update check, the same deal as the daemon's:
// every few hours it asks concierge.runwisp.com for the latest Station
// release, and the request carries an anonymous usage ping (a random
// installation ID, the build, and a few totals: orgs, users, runners, tasks,
// machines). It never sends names, emails, hostnames, task content, or
// anything else an operator typed. RUNWISP_CHECK_UPDATES=false turns it off,
// and dev builds (buildinfo.Version "dev") never check. Every failure is
// dropped: the station runs the same offline, the notice just never shows.
package update

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/runwisp/station-backend/internal/platform/timex"
)

// DefaultURL is concierge's Station endpoint, the same service that answers
// the daemon's update checks.
const DefaultURL = "https://concierge.runwisp.com/v1/station"

const (
	// FirstDelay is how long after boot the first check goes out: long enough
	// that a process crash-looping on bad config doesn't check on every start,
	// short enough that an install tried for an afternoon is counted.
	FirstDelay = 5 * time.Minute
	// FallbackInterval is the wait after a failed check or an answer without
	// a usable ttl.
	FallbackInterval = 6 * time.Hour
	// MinInterval clamps a too-eager ttl so a misconfigured concierge can't
	// make the station hammer it.
	MinInterval = time.Hour
)

// Disclosure is logged once at startup while the check is on, so an operator
// learns what leaves the box, and how to stop it, without reading any docs.
const Disclosure = "update check is on: every few hours this asks concierge.runwisp.com for the latest release, " +
	"sending a random installation ID, the version/os/arch, org/user/runner/task totals and the license machine count; " +
	"set RUNWISP_CHECK_UPDATES=false to turn it off"

// Platform is the platform-DB surface the ping reads.
type Platform interface {
	InstallationID(ctx context.Context) (string, error)
	CountUsers(ctx context.Context) (int64, error)
	ListActiveOrganizationIDs(ctx context.Context) ([]string, error)
}

// OrgCounter returns one org's registered runner and task totals.
type OrgCounter interface {
	UsageCounts(ctx context.Context, orgID string) (runners, tasks int64, err error)
}

// Source is where the ping's totals come from: the scheduler's repos.
type Source struct {
	Platform Platform
	Orgs     OrgCounter
	// Machines reads the license meter; nil reports 0.
	Machines func() int
}

// Ping is the entire payload. Every field is a privacy decision: adding one
// means updating the Update check section of docs/monitoring.md too.
type Ping struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	Orgs    int    `json:"orgs"`
	Users   int64  `json:"users"`
	Runners int64  `json:"runners"`
	Tasks   int64  `json:"tasks"`
	// Machines is the license meter: the 95th percentile of hourly connected
	// daemons over the last 30 days.
	Machines int `json:"machines"`
}

// answer is concierge's reply: the latest Station release and how many
// seconds to wait before asking again.
type answer struct {
	Version string `json:"version"`
	TTL     int    `json:"ttl"`
}

// Checker asks for the latest release every ttl and remembers whether it is
// newer than Version. The host builds it (nil while the check is off) and the
// scheduler runs it with its repos as the Source.
type Checker struct {
	Version string
	URL     string // default DefaultURL
	Clock   timex.Clock
	Logger  *slog.Logger

	mu     sync.RWMutex
	latest string
}

// Latest is a release newer than the running one, or "" when there is none,
// it isn't known yet, or c is nil (the check is off).
func (c *Checker) Latest() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.latest
}

// Run loops until ctx is cancelled: the first check FirstDelay after boot,
// then one per ttl.
func (c *Checker) Run(ctx context.Context, src Source) error {
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}
	client := &http.Client{Timeout: 10 * time.Second}
	wait := FirstDelay
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-c.Clock.After(wait):
		}
		wait = FallbackInterval
		a, err := c.check(ctx, client, src, logger)
		if err != nil {
			// The last answer stands: a notice already shown stays through
			// an outage.
			logger.Debug("update check failed", "err", err)
			continue
		}
		latest := ""
		if IsNewer(a.Version, c.Version) {
			latest = a.Version
		}
		c.mu.Lock()
		c.latest = latest
		c.mu.Unlock()
		if a.TTL > 0 {
			wait = max(time.Duration(a.TTL)*time.Second, MinInterval)
		}
	}
}

// check sends one Ping and reads the answer. A failure is dropped: no retry,
// no queue.
func (c *Checker) check(ctx context.Context, client *http.Client, src Source, logger *slog.Logger) (answer, error) {
	p, err := c.collect(ctx, src, logger)
	if err != nil {
		return answer{}, err
	}
	body, err := json.Marshal(p)
	if err != nil {
		return answer{}, err
	}
	logger.Debug("update check: sending", "payload", string(body))
	url := c.URL
	if url == "" {
		url = DefaultURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return answer{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "runwisp-station/"+c.Version)
	resp, err := client.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return answer{}, fmt.Errorf("concierge returned HTTP %d", resp.StatusCode)
	}
	var a answer
	if err := json.NewDecoder(resp.Body).Decode(&a); err != nil {
		return answer{}, fmt.Errorf("decode answer: %w", err)
	}
	return a, nil
}

func (c *Checker) collect(ctx context.Context, src Source, logger *slog.Logger) (Ping, error) {
	id, err := src.Platform.InstallationID(ctx)
	if err != nil {
		return Ping{}, fmt.Errorf("installation id: %w", err)
	}
	users, err := src.Platform.CountUsers(ctx)
	if err != nil {
		return Ping{}, fmt.Errorf("count users: %w", err)
	}
	orgIDs, err := src.Platform.ListActiveOrganizationIDs(ctx)
	if err != nil {
		return Ping{}, fmt.Errorf("list orgs: %w", err)
	}
	p := Ping{
		ID: id, Version: c.Version,
		OS: runtime.GOOS, Arch: runtime.GOARCH,
		Orgs: len(orgIDs), Users: users,
	}
	if src.Machines != nil {
		p.Machines = src.Machines()
	}
	for _, orgID := range orgIDs {
		runners, tasks, err := src.Orgs.UsageCounts(ctx, orgID)
		if err != nil {
			// One unreachable org shouldn't cost the whole check; its totals
			// are just missing from this ping.
			logger.Debug("update check: org counts", "org", orgID, "err", err)
			continue
		}
		p.Runners += runners
		p.Tasks += tasks
	}
	return p, nil
}

// IsNewer reports whether latest is a strictly higher semver than current.
// Either one not being a version (a "dev" build) is never newer.
func IsNewer(latest, current string) bool {
	lv, cv := vPrefixed(latest), vPrefixed(current)
	return semver.IsValid(lv) && semver.IsValid(cv) && semver.Compare(lv, cv) > 0
}

// vPrefixed adds the leading "v" golang.org/x/mod/semver requires.
func vPrefixed(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.HasPrefix(v, "v") {
		return v
	}
	return "v" + v
}
