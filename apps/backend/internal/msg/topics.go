package msg

import "fmt"

// Queue consumers. Two topic sets are queued at-least-once: the dispatch
// queue (cmd.execution.>: enqueue/dispatch/stop/report) and the notification
// queue (events.notification.*.raised, retried while the delivery consumer is
// busy or failing; in memory, so a station restart loses pending deliveries).
// Every other topic in this package is best-effort fan-out.
const (
	ConsumerScheduler = "scheduler"
	// ConsumerSchedulerReport drains the queued terminal-report copy
	// (cmd.execution.report.>).
	ConsumerSchedulerReport = "scheduler-report"
	// ConsumerHubDispatch / ConsumerHubStop deliver dispatch and stop
	// commands to the runner's WS connection.
	ConsumerHubDispatch = "hub-dispatch"
	ConsumerHubStop     = "hub-stop"
	// ConsumerNotifyDelivery drains the notification queue.
	ConsumerNotifyDelivery = "notify-delivery"
)

// Topic filters ('*' matches one token, '>' the rest; not Go fmt).
//
// A topic in the dispatch queue belongs to exactly one queue consumer. The
// four cmd.execution.* tiers are disjoint by their third token
// (enqueue | dispatch | stop | report), so each message has one consumer.
const (
	TopicFilterCmdExecutionEnqueue = "cmd.execution.enqueue.>"
	TopicFilterCmdExecutionReport  = "cmd.execution.report.>"
	TopicFilterCmdExecutionAll     = "cmd.execution.>"
	// The statewriter's two state subscriptions. Deliberately not
	// events.execution.>: that also matches events.execution.log and the
	// log/logsearch response topics, and a live-log burst would fill the
	// subscriber's mailbox and crowd out (drop) the state updates.
	TopicFilterEventsExecutionUpdate     = "events.execution.*.*.update"
	TopicFilterEventsExecutionDiagnostic = "events.execution.*.*.diagnostic"
	TopicFilterEventsRunner              = "events.runner.>"
	TopicFilterEventsRunnerTokenUsed     = "events.runner.*.*.token_used"
	TopicFilterEventsSchedule            = "events.schedule.>"
)

// Static topics (no token interpolation).
const (
	TopicReqRunnerAuth = "req.runner.auth"
	// TopicReqRunnerTasksSync is Hub → API request-reply: apply a daemon's
	// task catalog (RunnerTasksSyncRequest).
	TopicReqRunnerTasksSync = "req.runner.tasks.sync"
	// TopicReqRunnerTasksHash is Hub → API request-reply: whether a daemon's
	// catalog hash is the one the station last synced (RunnerTasksHashRequest).
	TopicReqRunnerTasksHash = "req.runner.tasks.hash"
	// TopicReqLogUploads is Hub → API request-reply: signed upload targets for
	// a run's log archive or chunks, asked for by the runner running it.
	TopicReqLogUploads = "req.log.uploads"
	// TopicReqRunnerAgent is API → Hub request-reply: restart or upgrade a
	// runner's daemons (RunnerAgentRequest), one result per daemon.
	TopicReqRunnerAgent = "req.runner.agent"
	// TopicReqServiceControl is API → Hub request-reply: a ServiceControlCmd
	// whose per-daemon results the caller waits for.
	TopicReqServiceControl = "req.service.control"
	// TopicExecutionDispatch is published by Scheduler to run an execution on
	// a runner; Hub consumes it and sends execution:dispatch over the
	// runner's WS (queued).
	TopicExecutionDispatch = "cmd.execution.dispatch"
	// TopicExecutionStop is published by Scheduler to stop a dispatched or
	// running execution; Hub forwards execution:stop to the runner (queued).
	TopicExecutionStop = "cmd.execution.stop"
	// TopicExecutionLog carries live log chunks from Hub to the API's SSE
	// viewers (best-effort, only while someone is watching).
	TopicExecutionLog = "events.execution.log"
)

// TopicExecutionEnqueue is published by API to enqueue a manual run.
//
//	cmd.execution.enqueue.{orgID}
func TopicExecutionEnqueue(orgID string) string {
	return "cmd.execution.enqueue." + orgID
}

// TopicLogListen / TopicLogStop / TopicLogRequest are the dashboard's
// live-tail control plane: API publishes; Hub subscribes and routes the
// command to the runner's WS connection.
//
//	cmd.log.listen.{orgID}.{runnerID}
//	cmd.log.stop.{orgID}.{runnerID}
//	cmd.log.request.{orgID}.{runnerID}
func TopicLogListen(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.log.listen.%s.%s", orgID, runnerID)
}
func TopicLogStop(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.log.stop.%s.%s", orgID, runnerID)
}
func TopicLogRequest(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.log.request.%s.%s", orgID, runnerID)
}

// TopicLogSearch carries a per-execution log full-text search command from
// API to Hub, which sends log:search over the runner's WS. Same
// {orgID}.{runnerID} routing convention as the other cmd.log.* commands.
//
//	cmd.log.search.{orgID}.{runnerID}
func TopicLogSearch(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.log.search.%s.%s", orgID, runnerID)
}

// TopicLogGrep carries an org-wide log search's LogGrepCmd and LogGrepCancel
// from API to Hub, which sends log:search and cancel over the
// runner's WS. One topic for both keeps a cancel behind its commands.
//
//	cmd.log.grep.{orgID}.{runnerID}
func TopicLogGrep(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.log.grep.%s.%s", orgID, runnerID)
}

// TopicLogGrepEvents is the request-scoped topic Hub answers a search's
// LogGrepCmds on with LogGrepEvents. The API subscribes to it before it
// publishes the commands.
//
//	events.log.grep.{requestID}
func TopicLogGrepEvents(requestID string) string {
	return "events.log.grep." + requestID
}

// TopicRunnerDisconnect is published by API when a runner token is revoked or
// a runner deleted; Hub closes the runner's matching sockets so a revoked
// credential doesn't stay connected until the daemon next reconnects.
//
//	cmd.runner.disconnect.{orgID}.{runnerID}
func TopicRunnerDisconnect(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.runner.disconnect.%s.%s", orgID, runnerID)
}

// TopicServiceApply is published by API when a service task is created/updated
// (or re-asserted on runner reconnect); Hub subscribes and sends service:apply
// over the runner's WS. Same {orgID}.{runnerID} routing convention as the
// cmd.log.* commands.
//
//	cmd.service.apply.{orgID}.{runnerID}
func TopicServiceApply(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.service.apply.%s.%s", orgID, runnerID)
}

// TopicServiceControl is published by API for a service action nobody waits
// on (reconcile, removal); Hub sends it over the runner's WS.
//
//	cmd.service.control.{orgID}.{runnerID}
func TopicServiceControl(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.service.control.%s.%s", orgID, runnerID)
}

// Filter patterns for the hub's cmd.* subscriptions.
const (
	TopicFilterCmdLogListen        = "cmd.log.listen.>"
	TopicFilterCmdLogStop          = "cmd.log.stop.>"
	TopicFilterCmdLogRequest       = "cmd.log.request.>"
	TopicFilterCmdLogSearch        = "cmd.log.search.>"
	TopicFilterCmdLogGrep          = "cmd.log.grep.>"
	TopicFilterCmdRunnerDisconnect = "cmd.runner.disconnect.>"
	TopicFilterCmdServiceApply     = "cmd.service.apply.>"
	TopicFilterCmdServiceControl   = "cmd.service.control.>"
)

// TopicExecutionUpdate is published by Hub on every execution state
// transition received from a daemon.
//
//	events.execution.{orgID}.{executionID}.update
func TopicExecutionUpdate(orgID, executionID string) string {
	return fmt.Sprintf("events.execution.%s.%s.update", orgID, executionID)
}

// TopicExecutionReport is the QUEUED twin of TopicExecutionUpdate, on the
// dispatch queue (its cmd.execution.> filter already covers this topic). Every
// update that has no other reconciler is dual-published here: Hub's running
// and terminal reports, and the API's stopping intent. Acks are not (the ack deadline sweep re-dispatches a lost one). The
// best-effort update remains the SSE fast path; this copy is redelivered until
// the scheduler-report consumer acks it, so a dropped best-effort event or a
// failing apply does not strand the row. The queue is in memory: a station
// restart loses it, and a row left `running` is then terminalized by the
// worker's expected_terminal_by reconciliation (see scheduler/timeouts). The
// consumer reuses the statewriter's guarded applies, so consuming both copies
// converges.
//
//	cmd.execution.report.{orgID}
func TopicExecutionReport(orgID string) string {
	return "cmd.execution.report." + orgID
}

// TopicExecutionReportDone is published by the scheduler-report consumer once
// a daemon's queued report is applied (or abandoned after its last delivery),
// so Hub can acknowledge the daemon's update only when the row is written.
// Best-effort: a lost one only delays the ack until the daemon reconnects and
// resends.
const TopicExecutionReportDone = "events.execution.report.done"

// TopicExecutionDiagnostic is published by Hub when a daemon refuses a
// dispatch or a stop. Best-effort (cheap, lossy-tolerant): a lost diagnostic is
// recovered by the scheduler's ack/stop deadline sweeps.
//
//	events.execution.{orgID}.{executionID}.diagnostic
//
// Connection-scoped errors (no executionId) use the literal "conn" token so
// the topic stays five tokens deep for TopicFilterEventsExecutionDiagnostic.
func TopicExecutionDiagnostic(orgID, executionID string) string {
	if executionID == "" {
		executionID = "conn"
	}
	return fmt.Sprintf("events.execution.%s.%s.diagnostic", orgID, executionID)
}

