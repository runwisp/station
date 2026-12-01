package msg

import (
	"time"

	"github.com/runwisp/station-backend/internal/logquery"
)

// LogGrepCmd asks Hub to grep the local logs of one daemon of a runner for an
// org-wide log search (log:search over many runs). ConnectionID names that daemon: a runner
// with several daemons gets one command per daemon, as each holds its own
// runs' logs. Hub answers on TopicLogGrepEvents(RequestID) with one
// LogGrepEvent per hits frame and a Done one at the end, also when the
// command can't be sent.
//
// Terms are compiled by the API (logquery) from the user's query. TaskIDs
// (station task IDs) and TaskNames (the daemon's runwisp.toml names) are the
// tasks to search, both empty for all. Since and Until bound the run start in unix ms, 0
// for no bound.
type LogGrepCmd struct {
	RequestID     string          `json:"requestId"`
	OrgID         string          `json:"orgId"`
	RunnerID      string          `json:"runnerId"`
	ConnectionID  string          `json:"connectionId"`
	Terms         []logquery.Term `json:"terms"`
	CaseSensitive bool            `json:"caseSensitive,omitempty"`
	TaskIDs       []string        `json:"taskIds,omitempty"`
	TaskNames     []string        `json:"taskNames,omitempty"`
	Since         int64           `json:"since,omitempty"`
	Until         int64           `json:"until,omitempty"`
	Context       int             `json:"context,omitempty"`
	MaxHits       int             `json:"maxHits"`
	MaxBytes      int             `json:"maxBytes,omitempty"`
	Timeout       time.Duration   `json:"timeout"`
}

// LogGrepCancel ends every grep of RequestID on the runner: Hub sends
// cancel and stops forwarding its frames. It travels on the
// commands' own topic so Hub handles it after them; Cancel is always true
// and tells the two payloads apart.
type LogGrepCancel struct {
	RequestID string `json:"requestId"`
	OrgID     string `json:"orgId"`
	RunnerID  string `json:"runnerId"`
	Cancel    bool   `json:"cancel"`
}

// LogGrepEvent is one step of one daemon's grep: a hits frame, or (Done) its
// end. Progress is cumulative for that daemon. Stopped says why a finished
// grep ended (the daemon's open enum: done, maxHits, maxBytes, timeout,
// cancelled); Err, when set, why it failed or was never sent.
type LogGrepEvent struct {
	RunnerID     string          `json:"runnerId"`
	ConnectionID string          `json:"connectionId"`
	Hits         []LogGrepHit    `json:"hits,omitempty"`
	Progress     LogGrepProgress `json:"progress"`
	Done         bool            `json:"done,omitempty"`
	Stopped      string          `json:"stopped,omitempty"`
	Err          string          `json:"err,omitempty"`
}

// LogGrepHit is a matching line of one run with its context lines. Line
// numbers are absolute, as in the run's log.
type LogGrepHit struct {
	ExecutionID string    `json:"executionId"`
	Line        LogLine   `json:"line"`
	Before      []LogLine `json:"before,omitempty"`
	After       []LogLine `json:"after,omitempty"`
}

// LogGrepProgress is how far a grep got.
type LogGrepProgress struct {
	RunsScanned  int   `json:"runsScanned"`
	RunsTotal    int   `json:"runsTotal"`
	BytesScanned int64 `json:"bytesScanned"`
}
