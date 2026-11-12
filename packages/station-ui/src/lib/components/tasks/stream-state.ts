/**
 * The set of states the backend SSE log stream reports via named
 * `event: status` frames
 * (apps/backend/internal/services/api/sse/handler.go). The dashboard's
 * log-streaming client parses these and feeds them to RunStatusBanner so
 * the UI always knows what the live stream is doing.
 */
export type StreamStatusState =
    | "replay-started"
    | "replay-timeout"
    | "replay-error"
    // Client-side only: the log lives on the runner and the runner is offline.
    | "runner-offline"
    | "waiting-for-daemon"
    | "viewer-attached"
    | "live"
    | "heartbeat"
    | "terminal";
