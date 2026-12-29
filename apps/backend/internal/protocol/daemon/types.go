// SPDX-FileCopyrightText: PoppyCake, s.r.o.
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"encoding/json"
	"regexp"
	"slices"
	"time"
)

// Subprotocol is the WebSocket subprotocol of protocol v1. It is the only
// version marker: messages carry none.
const Subprotocol = "runwisp.v1"

// Message names (the envelope `type`) of protocol v1. Hand-maintained (like
// doc.go) and preserved across regeneration, see
// scripts/gen-daemon-types.sh. Keep in sync with the message names in the
// daemon repo's packages/asyncapi/asyncapi.yaml.
const (
	// authentication, before the channel is encrypted
	TypeAuthInit      = "auth:init"
	TypeAuthChallenge = "auth:challenge"
	TypeAuthProof     = "auth:proof"

	// session, both directions where it applies
	TypeHello   = "hello"
	TypeWelcome = "welcome"
	TypeGoodbye = "goodbye"
	TypePing    = "ping"
	TypePong    = "pong"
	TypeResult  = "result"
	TypeAck     = "ack"
	TypeCancel  = "cancel"

	// agent
	TypeAgentUpdate  = "agent:update"
	TypeAgentStats   = "agent:stats"
	TypeAgentRestart = "agent:restart"
	TypeAgentUpgrade = "agent:upgrade"

	// tasks
	TypeTasksSync = "tasks:sync"

	// executions
	TypeExecutionDispatch = "execution:dispatch"
	TypeExecutionStop     = "execution:stop"
	TypeExecutionUpdate   = "execution:update"

	// logs
	TypeLogSubscribe  = "log:subscribe"
	TypeLogLines      = "log:lines"
	TypeLogSearch     = "log:search"
	TypeLogSearchHits = "log:search:hits"
	TypeUploadRequest = "upload:request"

	// usage
	TypeUsageSubscribe = "usage:subscribe"
	TypeUsageChunks    = "usage:chunks"
	TypeUsageReport    = "usage:report"
	TypeUsageCurrent   = "usage:current"

	// services
	TypeServiceApply   = "service:apply"
	TypeServiceControl = "service:control"
	TypeServiceRemove  = "service:remove"
	TypeServiceStatus  = "service:status"
)

// DaemonToStationTypes is every frame type a daemon may send (the spec's
// daemonToStation channel). The hub's metric label allow-list must stay a
// superset of it so a real frame never folds to the "other" label.
var DaemonToStationTypes = []string{
	TypeHello,
	TypeGoodbye,
	TypePing,
	TypeResult,
	TypeAgentUpdate,
	TypeAgentStats,
	TypeTasksSync,
	TypeExecutionUpdate,
	TypeLogLines,
	TypeLogSearchHits,
	TypeUploadRequest,
	TypeServiceStatus,
	TypeUsageChunks,
	TypeUsageReport,
}

// FeatureSecrets is the feature RunOptions.Secrets and `${NAME}` references
// in an HTTP spec need.
const FeatureSecrets = "exec.secrets"

// SecretsFeatures is the features a run of spec with env and secrets needs:
// SpecFeature, plus FeatureSecrets when it sets secrets or is an HTTP spec
// referencing (`${NAME}`) a name env or secrets define. A reference to an
// undefined name stays literal on any daemon, so it needs nothing.
func SecretsFeatures(spec ExecutionSpec, env, secrets map[string]string) []string {
	feature := SpecFeature(spec)
	var out []string
	if feature != "" {
		out = append(out, feature)
	}
	if len(secrets) > 0 || feature == "exec.http" && refsDefined(spec, env) {
		out = append(out, FeatureSecrets)
	}
	return out
}

// specRef matches a `${NAME}` reference; group 1 is a `$` escaping it.
var specRef = regexp.MustCompile(`(\$?)\$\{([^}]*)\}`)

// refsDefined reports whether spec references a name in env.
func refsDefined(spec ExecutionSpec, env map[string]string) bool {
	for _, m := range specRef.FindAllSubmatch(spec, -1) {
		if _, ok := env[string(m[2])]; ok && len(m[1]) == 0 {
			return true
		}
	}
	return false
}

// SpecFeature is the feature a daemon needs to run spec: "exec." + its type.
// "" when spec is absent or names no type.
func SpecFeature(spec ExecutionSpec) string {
	var head struct {
		Type string `json:"type"`
	}
	if len(spec) == 0 || json.Unmarshal(spec, &head) != nil || head.Type == "" {
		return ""
	}
	return "exec." + head.Type
}

// TimeFromMs reads a protocol time (Unix ms, UTC); 0 means unset and
// returns nil.
func TimeFromMs(ms int64) *time.Time {
	if ms == 0 {
		return nil
	}
	t := time.UnixMilli(ms).UTC()
	return &t
}

// Error makes a result's error usable as a Go error: "code: message".
func (e *ErrorInfo) Error() string { return string(e.Code) + ": " + e.Message }

// Checked is o without the knobs the protocol refuses (a negative stop window
// or log cap, an unknown logOnFull), nil when none is left: an omitted knob
// keeps the daemon's default. Failures and Env nil are unset, empty is a value.
func (o RunOptions) Checked() *RunOptions {
	if o.GracefulStopMs != nil && *o.GracefulStopMs < 0 {
		o.GracefulStopMs = nil
	}
	o.LogMaxBytes = max(o.LogMaxBytes, 0)
	if !slices.Contains(LogOnFullValues, o.LogOnFull) {
		o.LogOnFull = ""
	}
	if o.Env == nil && o.Secrets == nil && o.Failures == nil && o.GracefulStopMs == nil && o.LogMaxBytes == 0 && o.LogOnFull == "" {
		return nil
	}
	return &o
}
