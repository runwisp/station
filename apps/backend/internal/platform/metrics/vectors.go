package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// registerVectors creates and registers every runwisp_* metric. Called
// once from New(). Each vector's label set is fixed and bounded: see
// the package doc comment for the rules.
func (r *Registry) registerVectors() {
	f := promauto.With(prometheus.WrapRegistererWith(prometheus.Labels{"service": string(r.Service)}, r.reg))

	r.HTTPRequests = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "runwisp_http_requests_total",
			Help: "HTTP requests served, labelled by chi route pattern (not raw path).",
		},
		[]string{"route", "method", "status"},
	)

	r.HTTPDuration = f.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "runwisp_http_request_duration_seconds",
			Help:    "HTTP request latency in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"route", "method"},
	)

	r.DBQueries = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "runwisp_db_queries_total",
			Help: "Database queries executed (incl. exec). db = platform | org.",
		},
		[]string{"db", "result"},
	)

	r.ExecutionsDispatch = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "runwisp_runs_dispatched_total",
			Help: "Scheduler decisions per run wake, by decision class.",
		},
		[]string{"decision"},
	)

	r.ExecutionsTerminal = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "runwisp_runs_terminal_total",
			Help: "Runs reaching a terminal state, by end_reason.",
		},
		[]string{"end_reason"},
	)

	r.HubWSConnections = f.NewGauge(prometheus.GaugeOpts{
		Name: "runwisp_hub_ws_connections",
		Help: "Currently-open daemon WebSocket connections.",
	})

	r.HubInboundFrames = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "runwisp_hub_inbound_frames_total",
			Help: "Daemon→hub WS frames received, by normalized frame type (else \"other\").",
		},
		[]string{"type"},
	)

	r.HubDispatchSendFailures = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "runwisp_hub_dispatch_send_failures_total",
			Help: "Dispatch frames that could not be delivered to a daemon, by fixed reason.",
		},
		[]string{"reason"},
	)

	r.HubDaemonErrors = f.NewCounterVec(
		prometheus.CounterOpts{
			Name: "runwisp_hub_daemon_errors_total",
			Help: "Commands the daemon refused, by error code (else \"other\").",
		},
		[]string{"code"},
	)

	r.WakeIndexBuckets = f.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "runwisp_scheduler_wake_index_size",
			Help: "Wake index membership coarse-bucket gauge (1, 10, 100, 1000+).",
		},
		[]string{"bucket"},
	)
}

// Result maps a success flag to the canonical {result="ok"|"error"} label
// value shared by every runwisp metric vector.
func Result(ok bool) string {
	if ok {
		return "ok"
	}
	return "error"
}
