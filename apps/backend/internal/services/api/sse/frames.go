package sse

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/runwisp/station-backend/internal/msg"
)

// sseFrame is the JSON shape the dashboard parses out of each `data:` line.
// A frame with no lines and final=false is the keepalive heartbeat.
type sseFrame struct {
	ExecutionID string        `json:"runId"`
	Lines       []msg.LogLine `json:"lines"`
	Final       bool          `json:"final"`
}

// statusFrame is the JSON payload of a named `event: status` SSE frame. It
// rides a separate event name so the dashboard's log-frame parser never
// confuses it with a log `data:` frame.
type statusFrame struct {
	ExecutionID string `json:"runId"`
	State       string `json:"state"`
	Detail      string `json:"detail,omitempty"`
	Ts          int64  `json:"ts"`
}

// writeStatus emits one `event: status` frame. Returns false if the write
// fails (client gone) so callers can bail out like writeFrame.
func (h *Handler) writeStatus(w http.ResponseWriter, flusher http.Flusher, executionID, state, detail string) bool {
	return writeSSE(w, flusher, "status", statusFrame{
		ExecutionID: executionID,
		State:       state,
		Detail:      detail,
		Ts:          h.clock.Now().UnixMilli(),
	})
}

func writeFrame(w http.ResponseWriter, flusher http.Flusher, frame sseFrame) bool {
	if frame.Lines == nil {
		frame.Lines = []msg.LogLine{} // keep `lines` an array on the wire
	}
	return writeSSE(w, flusher, "", frame)
}

// writeSSE marshals v and writes it as one SSE frame, named event unless that
// is empty. Returns false if the write fails (client gone) so callers can bail
// out.
func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, v any) bool {
	body, err := json.Marshal(v)
	if err != nil {
		return false
	}
	if event != "" {
		event = "event: " + event + "\n"
	}
	if _, err := fmt.Fprintf(w, "%sdata: %s\n\n", event, body); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

// parseFromLine reads the fromLine query parameter. Negative values mean
// "tail" (e.g. -1000 = last 1000 lines); absent defaults to the tail window.
func parseFromLine(r *http.Request) (int64, error) {
	v := r.URL.Query().Get("fromLine")
	if v == "" {
		return -defaultTailLines, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid fromLine: %q", v)
	}
	return n, nil
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// %q emits Go escapes (\x01, \a) that JSON does not accept; the
	// bad-fromLine message echoes a client-supplied query value, so a control
	// byte there must not turn the error into an unparseable body.
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
