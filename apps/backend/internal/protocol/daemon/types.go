// SPDX-FileCopyrightText: PoppyCake, s.r.o.
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"encoding/json"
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
