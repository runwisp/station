package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
)

// registerVectors creates and registers every runwisp_* metric. Called
// once from New(). Each vector's label set is fixed and bounded: see
// the package doc comment for the rules.
func (r *Registry) registerVectors() {
	constLabels := prometheus.Labels{"service": string(r.Service)}

	r.HTTPRequests = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "runwisp_http_requests_total",
			Help:        "HTTP requests served, labelled by chi route pattern (not raw path).",
			ConstLabels: constLabels,
		},
		[]string{"route", "method", "status"},
	)

	r.HTTPDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:        "runwisp_http_request_duration_seconds",
			Help:        "HTTP request latency in seconds.",
			ConstLabels: constLabels,
			Buckets:     prometheus.DefBuckets,
		},
		[]string{"route", "method"},
	)

	r.DBQueries = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "runwisp_db_queries_total",
			Help:        "Database queries executed (incl. exec). db = platform | org.",
			ConstLabels: constLabels,
		},
		[]string{"db", "result"},
	)

	r.ExecutionsDispatch = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "runwisp_runs_dispatched_total",
			Help:        "Scheduler decisions per run wake, by decision class.",
			ConstLabels: constLabels,
		},
		[]string{"decision"},
	)

	r.ExecutionsTerminal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "runwisp_runs_terminal_total",
			Help:        "Runs reaching a terminal state, by end_reason.",
			ConstLabels: constLabels,
		},
		[]string{"end_reason"},
	)

	r.HubWSConnections = prometheus.NewGauge(prometheus.GaugeOpts{
		Name:        "runwisp_hub_ws_connections",
		Help:        "Currently-open daemon WebSocket connections.",
		ConstLabels: constLabels,
	})

	r.HubInboundFrames = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "runwisp_hub_inbound_frames_total",
			Help:        "Daemon→hub WS frames received, by normalized frame type (else \"other\").",
			ConstLabels: constLabels,
		},
		[]string{"type"},
	)

	r.HubDispatchSendFailures = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "runwisp_hub_dispatch_send_failures_total",
			Help:        "Dispatch frames that could not be delivered to a daemon, by fixed reason.",
			ConstLabels: constLabels,
		},
		[]string{"reason"},
	)

	r.HubDaemonErrors = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name:        "runwisp_hub_daemon_errors_total",
			Help:        "Commands the daemon refused, by error code (else \"other\").",
			ConstLabels: constLabels,
		},
		[]string{"code"},
	)

	r.WakeIndexBuckets = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name:        "runwisp_scheduler_wake_index_size",
			Help:        "Wake index membership coarse-bucket gauge (1, 10, 100, 1000+).",
			ConstLabels: constLabels,
		},
		[]string{"bucket"},
	)

	r.reg.MustRegister(
		r.HTTPRequests,
		r.HTTPDuration,
		r.DBQueries,
		r.ExecutionsDispatch,
		r.ExecutionsTerminal,
		r.HubWSConnections,
		r.WakeIndexBuckets,
		r.HubInboundFrames,
		r.HubDispatchSendFailures,
		r.HubDaemonErrors,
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
