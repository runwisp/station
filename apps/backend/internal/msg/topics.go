package msg

import "fmt"

// Queue consumers. Four topic sets are queued at-least-once: the dispatch
// queue (cmd.execution.>: enqueue/dispatch/stop/report), the notification
// queue (events.notification.*.raised, retried while the delivery consumer is
// busy or failing; in memory, so a station restart loses pending deliveries),
// the runner events (events.runner.>, which re-declare a reconnecting
// daemon's services) and the service commands (cmd.service.>). Every other
// topic in this package is best-effort fan-out.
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
	// ConsumerServiceReconcile drains the runner events (the API re-declares
	// services on connect), ConsumerHubService the service commands.
	ConsumerServiceReconcile = "api-service-reconcile"
	ConsumerHubService       = "hub-service"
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
	// TopicReqUsageReport is Hub → API request-reply: store what a daemon
	// reported its tasks used (UsageReportRequest).
	TopicReqUsageReport = "req.usage.report"
	// TopicReqUsageCurrent is API → Hub request-reply: the report a daemon is
	// still filling (UsageCurrentRequest).
	TopicReqUsageCurrent = "req.usage.current"
	// TopicReqRunUsage is API → Hub request-reply: read a run's CPU and memory
	// history from the daemon that ran it (RunUsageRequest).
	TopicReqRunUsage = "req.usage.run"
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

// TopicServiceCmd carries a runner's ServiceCmds: API publishes a service's
// apply (created, updated, re-asserted on reconnect) and the actions nobody
// waits on (reconcile, removal); Hub sends them over the runner's WS. One
// topic per runner keeps an apply and a later control in order.
//
//	cmd.service.{orgID}.{runnerID}
func TopicServiceCmd(orgID, runnerID string) string {
	return fmt.Sprintf("cmd.service.%s.%s", orgID, runnerID)
}

// Filter patterns for the hub's cmd.* subscriptions.
const (
	TopicFilterCmdLogListen        = "cmd.log.listen.>"
	TopicFilterCmdLogStop          = "cmd.log.stop.>"
	TopicFilterCmdLogRequest       = "cmd.log.request.>"
	TopicFilterCmdLogSearch        = "cmd.log.search.>"
	TopicFilterCmdLogGrep          = "cmd.log.grep.>"
	TopicFilterCmdRunnerDisconnect = "cmd.runner.disconnect.>"
	TopicFilterCmdServiceAll       = "cmd.service.>"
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

// TopicExecutionLogResponse is the request-scoped reply topic for a log
// replay page. The requesting API handler subscribes to
// the exact requestID before publishing the matching cmd.log.request, then
// awaits a single message before timeout.
//
//	events.execution.log.response.{requestID}
func TopicExecutionLogResponse(requestID string) string {
	return "events.execution.log.response." + requestID
}

// TopicExecutionLogSearchResponse is the request-scoped reply topic for a
// log search result. Distinct from the replay response topic so a search and a
// replay in flight together never cross-decode; the requesting API handler subscribes to
// its own requestID before publishing cmd.log.search.
//
//	events.execution.logsearch.response.{requestID}
func TopicExecutionLogSearchResponse(requestID string) string {
	return "events.execution.logsearch.response." + requestID
}

// TopicRunnerConnected is published by Hub on every successful daemon WS
// auth. Scheduler subscribes to wake up the org.
//
//	events.runner.{orgID}.{runnerID}.connected
func TopicRunnerConnected(orgID, runnerID string) string {
	return fmt.Sprintf("events.runner.%s.%s.connected", orgID, runnerID)
}

// TopicRunnerDisconnected is published by Hub when a daemon WS closes.
//
//	events.runner.{orgID}.{runnerID}.disconnected
func TopicRunnerDisconnected(orgID, runnerID string) string {
	return fmt.Sprintf("events.runner.%s.%s.disconnected", orgID, runnerID)
}

// TopicRunnerEnvChanged is published by API when a runner's variables
// change. The servicereconcile consumer re-applies the runner's services so
// they pick the new env up; pending runs need nothing, dispatch reads the
// runner each pass.
//
//	events.runner.{orgID}.{runnerID}.env_changed
func TopicRunnerEnvChanged(orgID, runnerID string) string {
	return fmt.Sprintf("events.runner.%s.%s.env_changed", orgID, runnerID)
}

// TopicRunnerInventory is published by Hub when a daemon lists the
// executions it still owns in the hello that opens a connection.
// Scheduler crashes the active rows it no longer has.
//
//	events.runner.{orgID}.{runnerID}.inventory
func TopicRunnerInventory(orgID, runnerID string) string {
	return fmt.Sprintf("events.runner.%s.%s.inventory", orgID, runnerID)
}

// TopicRunnerTokenUsed is published by API when a runner token authenticates
// a daemon's WS upgrade. Scheduler arms the token's expiry warning.
//
//	events.runner.{orgID}.{runnerID}.token_used
func TopicRunnerTokenUsed(orgID, runnerID string) string {
	return fmt.Sprintf("events.runner.%s.%s.token_used", orgID, runnerID)
}

// TopicScheduleUpsert is published by API on schedule create/update so
// Scheduler recomputes wake.
//
//	events.schedule.{orgID}.upsert
func TopicScheduleUpsert(orgID string) string {
	return fmt.Sprintf("events.schedule.%s.upsert", orgID)
}

// TopicScheduleDelete is published by API on schedule delete.
//
//	events.schedule.{orgID}.delete
func TopicScheduleDelete(orgID string) string {
	return fmt.Sprintf("events.schedule.%s.delete", orgID)
}

// TopicNotificationInbox is published when an in-app notification row is
// written (created or coalesced) by the delivery consumer. The API subscribes
// to the wildcard form (TopicNotificationInboxAll) to push live inbox updates
// to dashboard SSE viewers; orgID is a ULID, so it never contains a dot and the
// topic stays four tokens deep.
//
//	events.notification.{orgID}.inbox
func TopicNotificationInbox(orgID string) string {
	return fmt.Sprintf("events.notification.%s.inbox", orgID)
}

// TopicNotificationInboxAll is the wildcard the API subscribes to so one
// subscription serves every org's viewers (demultiplexed by the event's orgId).
const TopicNotificationInboxAll = "events.notification.*.inbox"

// TopicNotificationRaised is queued by the scheduler terminal path on each
// terminal execution: it is the only topic of the notification queue, so a
// published event is held until the delivery consumer acks it.
//
//	events.notification.{orgID}.raised
func TopicNotificationRaised(orgID string) string {
	return fmt.Sprintf("events.notification.%s.raised", orgID)
}

// TopicNotificationRaisedAll is the wildcard topic set of the notification queue
// and the filter of the ConsumerNotifyDelivery consumer, demultiplexed by
// the payload's orgId. (events.notification.*.inbox is a separate best-effort
// topic and is NOT captured by this queue: it ends in a different token.)
const TopicNotificationRaisedAll = "events.notification.*.raised"

// TopicServiceStatus is published by Hub right after it records a daemon
// service:status snapshot in the state store. The API subscribes to the wildcard form
// (TopicServiceStatusAll) and pushes live patches to dashboard SSE viewers, so
// the service-detail page updates without polling. orgID is a ULID (no dot),
// so the topic stays four tokens deep.
//
//	events.service.{orgID}.status
func TopicServiceStatus(orgID string) string {
	return fmt.Sprintf("events.service.%s.status", orgID)
}

// TopicServiceStatusAll is the wildcard the API subscribes to so one
// subscription serves every org's viewers (demultiplexed by the event's orgId,
// then filtered to the requested task by the SSE handler).
const TopicServiceStatusAll = "events.service.*.status"

// TopicServiceAlert is published by Hub when a service transitions into the
// supervisor's `fatal` or `degraded` state (see ServiceAlertEvent). The
// scheduler subscribes to the wildcard form and raises a notification.
//
//	events.service.{orgID}.alert
func TopicServiceAlert(orgID string) string {
	return fmt.Sprintf("events.service.%s.alert", orgID)
}

// TopicServiceAlertAll is the scheduler's wildcard for TopicServiceAlert.
const TopicServiceAlertAll = "events.service.*.alert"
