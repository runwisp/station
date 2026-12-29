package metrics

// Hub-metric label normalizers. The hub-facing counters
// (runwisp_hub_inbound_frames_total, _dispatch_send_failures_total,
// _daemon_errors_total) MUST keep statically-bounded label values:
// see the package doc. These helpers collapse every
// observed value to a fixed set so a hostile or buggy daemon cannot blow up
// Prometheus cardinality. Callers pass the raw string; anything outside the
// known set folds to "other".

// Bounded reasons for runwisp_hub_dispatch_send_failures_total.
const (
	DispatchFailNoConnection = "no_connection" // runner not connected, or the named connection is gone
	DispatchFailBufferFull   = "buffer_full"   // per-conn send buffer saturated
	DispatchFailSendError    = "send_error"    // any other Send failure
)

// knownInboundFrameTypes is the daemon→hub WS frame-type allow-list for the
// bounded Prometheus label. It MUST stay a superset of every daemon→station
// type (daemon.DaemonToStationTypes) so a real frame never folds to "other";
// TestKnownInboundFrameTypes_CoversDaemonToStation (hub package) is the drift
// net. The station→daemon types are kept too so an echoed command still labels
// cleanly. This package can't import internal/protocol/daemon (Hub-only), so
// the strings are mirrored here and pinned by that test.
var knownInboundFrameTypes = map[string]struct{}{
	"hello":              {},
	"welcome":            {},
	"goodbye":            {},
	"ping":               {},
	"pong":               {},
	"result":             {},
	"ack":                {},
	"agent:update":       {},
	"agent:stats":        {},
	"agent:restart":      {},
	"agent:upgrade":      {},
	"tasks:sync":         {},
	"execution:dispatch": {},
	"execution:stop":     {},
	"execution:update":   {},
	"cancel":             {},
	"log:subscribe":      {},
	"log:lines":          {},
	"log:search":         {},
	"log:search:hits":    {},
	"usage:subscribe":    {},
	"usage:chunks":       {},
	"usage:report":       {},
	"usage:current":      {},
	"upload:request":     {},
	"service:apply":      {},
	"service:control":    {},
	"service:remove":     {},
	"service:status":     {},
}

// NormalizeInboundFrameType maps an arbitrary WS frame type to a bounded label
// value. Unknown types fold to "other".
func NormalizeInboundFrameType(t string) string {
	if _, ok := knownInboundFrameTypes[t]; ok {
		return t
	}
	return "other"
}

// knownDaemonErrorCodes is the protocol's error code enum (the `code` of a
// result's error). It is open, so a newer daemon's code folds to "other";
// TestKnownDaemonErrorCodes_CoverProtocol (hub package) pins the list.
var knownDaemonErrorCodes = map[string]struct{}{
	"invalid":      {},
	"unauthorized": {},
	"forbidden":    {},
	"not_found":    {},
	"conflict":     {},
	"unsupported":  {},
	"unavailable":  {},
	"busy":         {},
	"internal":     {},
}

// NormalizeDaemonErrorCode maps a daemon error code to a bounded
// label value. Unknown codes fold to "other".
func NormalizeDaemonErrorCode(code string) string {
	if _, ok := knownDaemonErrorCodes[code]; ok {
		return code
	}
	return "other"
}

// NormalizeDispatchFailReason maps a dispatch send-failure reason to the fixed
// set. Unknown reasons fold to "send_error" (the catch-all for delivery
// faults).
func NormalizeDispatchFailReason(reason string) string {
	switch reason {
	case DispatchFailNoConnection, DispatchFailBufferFull, DispatchFailSendError:
		return reason
	default:
		return DispatchFailSendError
	}
}
