package domain

import "time"

// CheckIn is a job that runs outside RunWisp and pings the station when it
// finishes. It is known by its name; setting it up or its first ping creates
// it.
type CheckIn struct {
	Name string
	// Cron is when a ping is expected, "" for no schedule. "@every 2h0m0s" is
	// an interval, counted from the last ping.
	Cron     string
	Timezone string
	// Late is how late a ping may be before it counts as missed; 0 = auto.
	Late time.Duration
	// Disabled: pings are recorded, nothing is expected and nothing alerts.
	Disabled  bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// CheckInHost is one machine that pings a check-in. Host is "" when the pings
// don't name a machine.
type CheckInHost struct {
	CheckIn      string
	Host         string
	FirstPingAt  time.Time
	LastPingAt   time.Time
	LastExitCode int
	// LastLate is how late the last ping came, when over what is allowed.
	LastLate time.Duration
	// Joined: it has pinged on schedule, so it is expected to. Until then its
	// pings are tests.
	Joined bool
	// ExpectedAt is the next expected ping and DueAt the moment it counts as
	// missed. Both nil while nothing is expected.
	ExpectedAt *time.Time
	DueAt      *time.Time
	// MissedAt is when the outage's first ping was missed, nil when it isn't
	// missed; LastMissedAt when its latest one was.
	MissedAt     *time.Time
	LastMissedAt *time.Time
	// Alerted: a failed or missed alert of its own is out.
	Alerted bool
	// Down: the machine stopped pinging; its own alert covers this one.
	Down    bool
	Removed bool
	// OldKey: its last ping used a ping key a rotation retired.
	OldKey bool
}

// CheckInPing is one ping, or with a nil ExitCode, an expected ping that
// never came.
type CheckInPing struct {
	Host     string
	At       time.Time
	ExitCode *int
	// Late is how late it came, when over what is allowed.
	Late time.Duration
	// OffSchedule: it came at no scheduled time (a test, or a run by hand).
	OffSchedule bool
}

// CheckInState is what a check-in, or one of its machines, needs from people.
type CheckInState string

const (
	CheckInFailed     CheckInState = "failed"      // the last ping reported a non-zero exit code
	CheckInMissed     CheckInState = "missed"      // the ping didn't come in time
	CheckInLate       CheckInState = "late"        // past the expected time, still allowed
	CheckInNoSchedule CheckInState = "no_schedule" // it pings, but nobody said when it should
	CheckInWaiting    CheckInState = "waiting"     // set up, never pinged
	CheckInConnected  CheckInState = "connected"   // only tests so far
	CheckInOK         CheckInState = "ok"
	CheckInDisabled   CheckInState = "disabled"
)

// CheckInRow is a check-in's place in the list: its state's rank (lower needs
// people more) and name.
type CheckInRow struct {
	Name string
	Rank int
}

// CheckInFilter narrows the list.
type CheckInFilter struct {
	Q string
	// Machine keeps the check-ins one machine pings, judged by it alone.
	Machine string
	// OldKey keeps those last pinged with a retired key.
	OldKey bool
	// Names, when non-nil, keeps only these.
	Names []string
}

// DownMachine is a machine that stopped pinging, not just one of its jobs.
type DownMachine struct {
	Host     string
	LastPing time.Time
	// Missed of its Of check-ins were missed so far.
	Missed, Of int
}

// DownCheckIn is a check-in a machine misses because the machine stopped.
type DownCheckIn struct {
	CheckIn, Host string
	// HadAlert: a missed alert of the check-in's own was out for it.
	HadAlert bool
	// WasDown: the machine was already known to have stopped.
	WasDown  bool
	LastPing time.Time
	// Missed is how many check-ins it misses.
	Missed int
}

// CheckInPingFilter narrows a check-in's pings: to one machine (Host), to the
// failed and missed ones (Bad), to [From, To), and to those older than the (BeforeAt, BeforeHost) cursor. Zero
// values don't narrow.
type CheckInPingFilter struct {
	Host       string
	Bad        bool
	From, To   time.Time
	BeforeAt   time.Time
	BeforeHost string
}

// PingKeys is an org's key for the ping URL. Old, when set, is the key a
// rotation retired; it keeps working until OldUntil.
type PingKeys struct {
	Current  string
	Old      string
	OldUntil time.Time
}
