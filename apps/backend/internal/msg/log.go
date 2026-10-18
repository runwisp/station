package msg

// LogLine is one absolutely-numbered log line as emitted by the daemon.
type LogLine struct {
	N         int64  `json:"n"`
	Ts        int64  `json:"ts,omitempty"` // unix ms; 0 if unavailable
	Stream    string `json:"stream"`       // "stdout" | "stderr" | "system"
	Text      string `json:"text"`
	Continued bool   `json:"continued,omitempty"`
}

// ExecutionLogEvent is the live-tail batch Hub publishes on the
// `events.execution.log` topic, one event per daemon log:lines frame. Carries `executionID` so API
// subscribers can filter (the topic is shared across executions). Lines are in ascending `n` order.
type ExecutionLogEvent struct {
	OrgID       string    `json:"orgId"`
	ExecutionID string    `json:"executionId"`
	Lines       []LogLine `json:"lines"`
}

// Upload purposes a LogUploadRequest names (the daemon's upload:request).
const (
	UploadLogArchive = "log.archive"
	UploadLogChunk   = "log.chunk"
)

// LogUploadRequest asks the API for signed upload targets on behalf of the
// runner that sent upload:request (RunnerID is the authenticated
// connection's): the run's log archive, or Count chunk targets from FromSeq
// on for a streamed run.
type LogUploadRequest struct {
	OrgID       string `json:"orgId"`
	RunnerID    string `json:"runnerId"`
	ExecutionID string `json:"executionId"`
	Purpose     string `json:"purpose"`
	FromSeq     int    `json:"fromSeq,omitempty"`
	Count       int    `json:"count,omitempty"`
}

// LogUploadTarget is one signed PUT. Seq is set for chunks. URL may be
// path-only; Hub completes it with the origin the daemon dialled.
type LogUploadTarget struct {
	Seq     int               `json:"seq,omitempty"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Key     string            `json:"key"`
}

// LogUploadReply carries the targets; fewer chunk targets than asked for
// (none at all, once the per-execution cap is reached) tell the daemon to stop
// streaming. Code (a daemon protocol error code) and Error are set when the
// request was refused.
type LogUploadReply struct {
	Targets []LogUploadTarget `json:"targets"`
	Code    string            `json:"code,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// RunDaemon names the daemon that ran an execution, as its row records it: the
// connection it was dispatched on and that daemon's fingerprint, which
// survives a reconnect. Both empty for a run never dispatched. A run's log
// lives on that daemon's disk, so Hub sends its log commands only there.
type RunDaemon struct {
	ConnectionID string `json:"connectionId,omitempty"`
	Fingerprint  string `json:"fingerprint,omitempty"`
}

// LogListenCmd asks Hub to stream a daemon's log lines live for the given
// execution: Hub subscribes to them (log:subscribe with follow) from FromLine
// on while the daemon is connected.
//
// Listen is level-triggered: the API re-publishes it on every SSE keepalive
// tick, not just at stream start. ViewerID identifies one SSE stream so Hub
// can keep a per-execution viewer set with expiry: a refresh extends the
// viewer's lease, a lapsed lease drops it, and the daemon stream stops only
// when the last viewer goes away. This is what lets the live tail resume
// within one keepalive interval after a station restart or daemon reconnect: the
// hub adopts the viewer on the next refresh and subscribes again over the new
// connection, even though it holds no prior state. FromLine is the first line
// the viewer hasn't got yet, so a re-subscription resumes without a gap;
// negative means the tail (the last -FromLine lines), for a viewer that has
// none.
//
// An empty ViewerID is treated as a single anonymous viewer keyed per
// (execution), so a listen without one still stops cleanly rather than leaking.
type LogListenCmd struct {
	OrgID       string    `json:"orgId"`
	RunnerID    string    `json:"runnerId"`
	ExecutionID string    `json:"executionId"`
	ViewerID    string    `json:"viewerId,omitempty"`
	FromLine    int64     `json:"fromLine,omitempty"`
	Daemon      RunDaemon `json:"daemon"`
}

// LogStopCmd is the corresponding "stop streaming" command. ViewerID, when
// set, removes exactly that viewer's lease; an empty ViewerID removes the
// anonymous-viewer lease. Explicit stop is immediate: it does not wait for
// lease expiry.
type LogStopCmd struct {
	OrgID       string `json:"orgId"`
	RunnerID    string `json:"runnerId"`
	ExecutionID string `json:"executionId"`
	ViewerID    string `json:"viewerId,omitempty"`
}

// LogReplayCmd asks the daemon (via Hub) for one bounded historical page
// of log lines. FromLine is the absolute starting line; negative means
// "tail" (e.g. -1000 = last 1000 lines).
type LogReplayCmd struct {
	OrgID       string    `json:"orgId"`
	RunnerID    string    `json:"runnerId"`
	ExecutionID string    `json:"executionId"`
	RequestID   string    `json:"requestId"`
	FromLine    int64     `json:"fromLine"`
	Limit       int64     `json:"limit"`
	Daemon      RunDaemon `json:"daemon"`
}

