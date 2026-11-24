package notifydelivery

import "fmt"

// notifyCoalesceKey names the per-(org, fingerprint) outbound-coalescing
// counter entry. The dedup store treats the whole string as an opaque map key.
// fingerprint is the kind|task|reason digest decideOutbound computes.
func notifyCoalesceKey(orgID, fingerprint string) string {
	return fmt.Sprintf("notify:coalesce:%s:%s", orgID, fingerprint)
}

// RunnerOfflineKey is the per-runner "an offline notification was raised for
// the current outage" flag. Set when runner.offline fires, cleared (and
// runner.online raised) on the next reconnect, which is how an online
// notification stays paired with an offline one without consumer-local memory
// or a DB column.
func RunnerOfflineKey(orgID, runnerID string) string {
	return fmt.Sprintf("notify:runner-offline:%s:%s", orgID, runnerID)
}

// QueueFullKey is the per-task "run.queue_full was raised for the current
// full-queue episode" flag (see retention.QueueFullAlert).
func QueueFullKey(orgID, taskID string) string {
	return fmt.Sprintf("notify:queue-full:%s:%s", orgID, taskID)
}

// notifySentKey marks one (execution, sink) delivery of a raised event as
// served (sent OR deliberately suppressed by coalescing) so a redelivery of
// the same event does not re-notify an already-served sink. sink is a notifier
// id (outbound) or the literal "inapp". The marker carries a short,
// self-expiring TTL covering only the redelivery span of a single message.
func notifySentKey(orgID, executionID, sink string) string {
	return fmt.Sprintf("notify:sent:%s:%s:%s", orgID, executionID, sink)
}
