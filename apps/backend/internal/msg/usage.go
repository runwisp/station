package msg

import "time"

// UsageTimeout is how long Hub waits for a daemon to answer a usage request;
// the API waits a little longer, then shows what is stored.
const UsageTimeout = 5 * time.Second

// UsageReportRequest is Hub -> API request-reply (TopicReqUsageReport): what the
// tasks of one daemon used over a few minutes.
type UsageReportRequest struct {
	OrgID       string      `json:"orgId"`
	RunnerID    string      `json:"runnerId"`
	Fingerprint string      `json:"fingerprint"`
	Report      UsageReport `json:"report"`
}

// UsageReport is a daemon's usage:report. The lists have a value per minute, or
// fewer when the rest are 0.
type UsageReport struct {
	StartAt        int64         `json:"startAt"` // Unix ms
	Cores          int           `json:"cores"`
	MemoryTotalKiB int64         `json:"memoryTotalKib"`
	Seconds        []int64       `json:"seconds"`
	Series         []UsageSeries `json:"series"`
}

// UsageSeries is one series of a report; Key is one of a usage.Block's.
type UsageSeries struct {
	Key              string  `json:"key"`
	CPUMs            []int64 `json:"cpuMs,omitempty"`
	MemoryKiBSeconds []int64 `json:"memoryKibSeconds,omitempty"`
	PeakMemoryKiB    []int64 `json:"peakMemoryKib,omitempty"`
	Runs             []int64 `json:"runs,omitempty"`
}

// UsageReportReply is empty once the report is stored, or carries a refusal's
// protocol error code.
type UsageReportReply struct {
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

// UsageCurrentRequest is API -> Hub request-reply (TopicReqUsageCurrent): the
// report the daemon on ConnectionID is still filling.
type UsageCurrentRequest struct {
	ConnectionID string `json:"connectionId"`
}

// UsageCurrentReply answers a UsageCurrentRequest; Error is why there is none.
type UsageCurrentReply struct {
	Report UsageReport `json:"report"`
	Error  string      `json:"error,omitempty"`
}

// RunUsageRequest is API -> Hub request-reply (TopicReqRunUsage): what the
// daemon that ran the execution has of its CPU and memory history from byte
// Offset of Chunk on.
type RunUsageRequest struct {
	OrgID       string    `json:"orgId"`
	RunnerID    string    `json:"runnerId"`
	ExecutionID string    `json:"executionId"`
	Daemon      RunDaemon `json:"daemon"`
	Chunk       int       `json:"chunk"`
	Offset      int       `json:"offset"`
}

// RunUsageReply answers a RunUsageRequest. More: it was cut at a size limit, ask
// again from where it ends. Error is why there is no answer.
type RunUsageReply struct {
	Parts []RunUsagePart `json:"parts"`
	More  bool           `json:"more,omitempty"`
	Error string         `json:"error,omitempty"`
}

// RunUsagePart is bytes of one chunk, from Offset on.
type RunUsagePart struct {
	Chunk   int    `json:"chunk"`
	StartAt int64  `json:"startAt"`
	Offset  int    `json:"offset"`
	Data    []byte `json:"data"`
}
