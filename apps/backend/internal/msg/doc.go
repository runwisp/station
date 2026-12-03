// Package msg is the ONLY place messaging topics and payload structs are
// declared (depguard-enforced). Cross-module contracts live here, not in
// any module package. Payloads are encoded with internal/platform/wire.
//
// Topic naming follows the topic taxonomy:
//
//	cmd.execution.enqueue.{orgId}        api → scheduler  (queued)
//	cmd.execution.dispatch               scheduler → hub  (queued)
//	cmd.execution.stop                   api → hub        (queued)
//	events.execution.{orgId}.{executionId}.update  hub → all (best-effort)
//	events.execution.log                 hub → api        (best-effort)
//	events.runner.{orgId}.{runnerId}.connected|disconnected  hub → all (queued)
//	cmd.service.{orgId}.{runnerId}       api → hub        (queued)
//	events.schedule.{orgId}.upsert|delete                    api → scheduler (best-effort)
//	events.org.{orgId}.deleted           api → all       (best-effort)
//	events.execution.skipped             scheduler → all  (best-effort)
//	req.runner.auth, req.runner.tasks.*, req.log.uploads   hub → api (request-reply)
//	req.runner.agent, req.service.control                   api → hub (request-reply)
//
// Field tags use json (consistent with daemon types).
package msg
