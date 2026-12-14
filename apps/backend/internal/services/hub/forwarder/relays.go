package forwarder

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// The daemon's commands to the station that the API answers. Each is relayed
// by request-reply off the read loop, so the round trip never stalls the
// daemon's other frames, and answered with exactly one result.

// relayTimeout bounds one API round trip; a daemon that gets no answer in
// time gets `unavailable` and asks again later.
const relayTimeout = 15 * time.Second

// maxRelaysPerConn bounds one connection's relays awaiting the API, each
// holding a goroutine and an API request for up to relayTimeout. A daemon's
// relays answer in milliseconds, so only a flood reaches it.
const maxRelaysPerConn = 32

// maxSyncTasks bounds one tasks:sync: far above any real runner's config.
const maxSyncTasks = 10_000

// goRelay runs relay off the read loop, or answers busy (retryable) while
// frame's connection already has maxRelaysPerConn in flight.
func (f *Forwarder) goRelay(frame wsserver.InboundFrame, relay func()) {
	conn := frame.ConnectionID
	f.mu.Lock()
	if f.relays[conn] >= maxRelaysPerConn {
		f.mu.Unlock()
		f.refuse(frame, wsserver.Refusal(daemon.ErrorCodeBusy, "too many requests in flight on this connection", true))
		return
	}
	f.relays[conn]++
	f.mu.Unlock()
	go func() {
		defer func() {
			f.mu.Lock()
			if f.relays[conn]--; f.relays[conn] <= 0 {
				delete(f.relays, conn)
			}
			f.mu.Unlock()
		}()
		relay()
	}()
}

func (f *Forwarder) relayTasksSync(frame wsserver.InboundFrame) {
	var sync daemon.TasksSync
	if err := json.Unmarshal(frame.Data, &sync); err != nil {
		f.refuse(frame, wsserver.Refusal(daemon.ErrorCodeInvalid, "malformed tasks:sync: "+err.Error(), false))
		return
	}
	if len(sync.Tasks) > maxSyncTasks {
		f.refuse(frame, wsserver.Refusal(daemon.ErrorCodeInvalid, "tasks:sync carries more tasks than a runner may have", false))
		return
	}
	req := msg.RunnerTasksSyncRequest{
		OrgID:    frame.OrgID,
		RunnerID: frame.RunnerID,
		Hash:     sync.Hash,
		Tasks:    make([]msg.RunnerTask, 0, len(sync.Tasks)),
	}
	for _, t := range sync.Tasks {
		// A spec type a newer daemon added, or a task past a bound, leaves
		// that task out, not the sync (an unknown kind is left out by the API).
		if !slices.Contains(specTypes, specType(t.Spec)) || pastSyncBound(t) {
			req.LeftOut = append(req.LeftOut, t.Name)
			continue
		}
		req.Tasks = append(req.Tasks, runnerTask(t))
	}
	f.goRelay(frame, func() {
		var reply msg.RunnerTasksSyncReply
		if failure := f.ask(msg.TopicReqRunnerTasksSync, req, &reply); failure != nil {
			f.refuse(frame, failure)
			return
		}
		if reply.Code != "" {
			f.refuse(frame, refusal(reply.Code, reply.Error))
			return
		}
		f.reply(frame, daemon.TasksSyncResult{Added: reply.Added, Updated: reply.Updated, Removed: reply.Removed, Total: reply.Total})
	})
}

func (f *Forwarder) relayUploadRequest(frame wsserver.InboundFrame) {
	var up daemon.UploadRequest
	if err := json.Unmarshal(frame.Data, &up); err != nil || !domain.ValidExecutionID(up.ExecutionID) {
		f.refuse(frame, wsserver.Refusal(daemon.ErrorCodeInvalid, "malformed upload:request", false))
		return
	}
	switch up.Purpose {
	case daemon.UploadPurposeLogArchive, daemon.UploadPurposeLogChunk:
	default:
		f.refuse(frame, wsserver.Refusal(daemon.ErrorCodeUnsupported, "the station has no uploads for "+string(up.Purpose), false))
		return
	}
	req := msg.LogUploadRequest{
		OrgID:       frame.OrgID,
		RunnerID:    frame.RunnerID,
		ExecutionID: up.ExecutionID,
		Purpose:     string(up.Purpose),
		FromChunk:   up.FromChunk,
		Count:       up.Count,
	}
	f.goRelay(frame, func() {
		var reply msg.LogUploadReply
		if failure := f.ask(msg.TopicReqLogUploads, req, &reply); failure != nil {
			f.refuse(frame, failure)
			return
		}
		if reply.Code != "" {
			f.refuse(frame, refusal(reply.Code, reply.Error))
			return
		}
		out := daemon.UploadRequestResult{Uploads: make([]daemon.UploadTarget, len(reply.Targets))}
		for i, t := range reply.Targets {
			headers := t.Headers
			if headers == nil {
				headers = map[string]string{}
			}
			out.Uploads[i] = daemon.UploadTarget{
				Chunk: t.Chunk,
				// Path-only URLs are completed with the origin this daemon dialled.
				URL:     f.sender.AbsoluteURL(frame.ConnectionID, t.URL),
				Method:  "PUT",
				Headers: headers,
				Key:     t.Key,
			}
		}
		f.reply(frame, out)
	})
}

// ask is one API round trip. It returns nil, or why it failed to answer the
// daemon with.
func (f *Forwarder) ask(topic string, req, reply any) *daemon.ErrorInfo {
	if f.requester == nil {
		return wsserver.Refusal(daemon.ErrorCodeUnavailable, "the station can't answer this now", true)
	}
	data, err := wire.Encode(req)
	if err != nil {
		return wsserver.Refusal(daemon.ErrorCodeInternal, err.Error(), false)
	}
	ctx, cancel := context.WithTimeout(context.Background(), relayTimeout)
	defer cancel()
	raw, err := f.requester.Request(ctx, topic, data, relayTimeout)
	if err == nil {
		err = wire.Decode(raw, reply)
	}
	if err != nil {
		f.logger.Warn("forwarder: relay to the API", "topic", topic, "err", err)
		return wsserver.Refusal(daemon.ErrorCodeUnavailable, "the station couldn't answer in time", true)
	}
	return nil
}

// refusal is the result for an API refusal. Only a malformed request is
// final; anything else may pass.
func refusal(code, message string) *daemon.ErrorInfo {
	c := daemon.ErrorCode(code)
	retryable := c != daemon.ErrorCodeInvalid && c != daemon.ErrorCodeNotFound && c != daemon.ErrorCodeForbidden &&
		c != daemon.ErrorCodeInternal
	return wsserver.Refusal(c, message, retryable)
}

// reply answers the daemon's command frame with data, its result.
func (f *Forwarder) reply(frame wsserver.InboundFrame, data any) {
	f.answer(frame, data, nil)
}

// refuse answers the daemon's command frame with a failure.
func (f *Forwarder) refuse(frame wsserver.InboundFrame, failure *daemon.ErrorInfo) {
	f.answer(frame, nil, failure)
}

func (f *Forwarder) answer(frame wsserver.InboundFrame, data any, failure *daemon.ErrorInfo) {
	if err := f.sender.Reply(frame.ConnectionID, frame.ID, data, failure); err != nil {
		f.logger.Debug("forwarder: reply", "connId", frame.ConnectionID, "type", frame.Type, "err", err)
	}
}

// runnerTask flattens a v1 task definition for the API. Zero numbers are
// "not set" on the wire, so they stay nil here. An enum value a newer daemon
// added becomes the spec's fallback for it, so the task still syncs.
func runnerTask(t daemon.TaskDefinition) msg.RunnerTask {
	rt := msg.RunnerTask{
		Name:           t.Name,
		Kind:           string(t.Kind),
		Group:          t.Group,
		Description:    t.Description,
		Enabled:        true, // a daemon's tasks have no disabled state
		Script:         daemon.StoredScript(t.Spec),
		Timeout:        positive(t.TimeoutMs),
		MaxConcurrent:  positive(t.MaxConcurrent),
		OnOverlap:      known(t.OnOverlap, daemon.OverlapPolicyValues, daemon.OverlapPolicySkip),
		RestartPolicy:  known(t.RestartPolicy, daemon.RestartPolicyValues, daemon.RestartPolicyNever),
		MaxRetries:     positive(t.MaxRetries),
		ManualTrigger:  t.ManualTrigger,
		RetryDelay:     t.RetryDelayMs,
		RetryBackoff:   known(t.RetryBackoff, daemon.BackoffValues, daemon.BackoffExponential),
		Jitter:         t.JitterMs,
		CatchUp:        known(t.CatchUp, daemon.CatchUpValues, daemon.CatchUpSkip),
		MaxCatchUpRuns: positive(t.MaxCatchUpRuns),
		SecretNames:    t.SecretNames,
	}
	if o := t.Options; o != nil {
		rt.Env = o.Env
		rt.GracefulStop = o.GracefulStopMs
		if o.LogMaxBytes > 0 {
			size := o.LogMaxBytes
			rt.LogMaxSize = &size
		}
		rt.LogOnFull = known(o.LogOnFull, daemon.LogOnFullValues, "")
	}
	for _, s := range t.Schedules {
		rt.Schedules = append(rt.Schedules, msg.RunnerTaskSchedule{Cron: s.Cron, Timezone: s.Timezone, Enabled: s.Enabled})
	}
	for _, p := range t.Params {
		rt.Params = append(rt.Params, msg.RunnerTaskParam{
			Key:      p.Key,
			Kind:     known(p.Kind, daemon.ParamKindValues, daemon.ParamKindOption),
			Type:     known(p.Type, daemon.ParamTypeValues, daemon.ParamTypeString),
			Required: p.Required, Default: p.Default,
			Choices: p.Choices, AllowCustom: p.AllowCustom, Description: p.Description,
		})
	}
	if c := t.Compose; c != nil {
		rt.ComposeService = c.Service
	}
	if s := t.Service; s != nil {
		rt.Instances = positive(s.Instances)
		rt.Autostart = &t.Autostart
		rt.RestartDelay = s.RestartDelayMs
		rt.RestartBackoff = known(s.RestartBackoff, daemon.BackoffValues, daemon.BackoffExponential)
		rt.BackoffResetAfter = s.BackoffResetAfterMs
	}
	return rt
}

// The spec's bounds on one task of a tasks:sync, measured on the wire.
const (
	maxSyncDescription = 16 << 10
	maxSyncSpec        = 256 << 10
	maxSyncEnv         = 64 << 10 // keys and values together
	maxSyncSchedules   = 100
	maxSyncInstances   = 64
)

// pastSyncBound reports whether t is past one of the spec's bounds.
func pastSyncBound(t daemon.TaskDefinition) bool {
	env := 0
	if t.Options != nil {
		for k, v := range t.Options.Env {
			env += len(k) + len(v)
		}
	}
	return len(t.Description) > maxSyncDescription || len(t.Spec) > maxSyncSpec || env > maxSyncEnv ||
		len(t.Schedules) > maxSyncSchedules || t.Service != nil && t.Service.Instances > maxSyncInstances
}

// specTypes are the ExecutionSpec types runwisp.v1 defines.
var specTypes = []string{"shell", "container", "compose", "http", "config"}

func specType(spec daemon.ExecutionSpec) string {
	var head struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(spec, &head)
	return head.Type
}

// known is v, or fallback when v is a value this station doesn't know.
// Empty, the default, stays empty.
func known[T ~string](v T, values []T, fallback T) string {
	if v == "" || slices.Contains(values, v) {
		return string(v)
	}
	return string(fallback)
}

func positive(v int) *int {
	if v <= 0 {
		return nil
	}
	return &v
}
