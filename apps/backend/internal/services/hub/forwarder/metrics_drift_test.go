package forwarder

import (
	"testing"

	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

// TestKnownInboundFrameTypes_CoversDaemonToStation is the drift net for the
// hand-mirrored metric allow-list in internal/platform/metrics (which can't
// import protocol/daemon: Hub-only). Every daemon→station frame type must map
// to itself, never folding to the bounded "other" label; a new type added to
// the protocol without updating the metric list fails here.
func TestKnownInboundFrameTypes_CoversDaemonToStation(t *testing.T) {
	for _, typ := range daemon.DaemonToStationTypes {
		if got := metrics.NormalizeInboundFrameType(typ); got != typ {
			t.Errorf("daemon→station type %q folds to %q, add it to metrics.knownInboundFrameTypes", typ, got)
		}
	}
}

// TestKnownDaemonErrorCodes_CoverProtocol pins the error-code label list to
// the protocol's codes.
func TestKnownDaemonErrorCodes_CoverProtocol(t *testing.T) {
	for _, code := range daemon.ErrorCodeValues {
		if got := metrics.NormalizeDaemonErrorCode(string(code)); got != string(code) {
			t.Errorf("error code %q folds to %q, add it to metrics.knownDaemonErrorCodes", code, got)
		}
	}
}
