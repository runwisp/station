// Package metrics is the observability surface. The station process owns one
// *prometheus.Registry (we do NOT use the global default registry because
// tests share state across packages with it). All vectors live in
// vectors.go and are constructed in New(); the chi mux exposes the registry
// via Handler() at /metrics.
//
// Cardinality discipline: every label set is statically bounded. No label
// uses taskId, executionId, runnerId, userId, route-with-id, or any other
// unbounded value, orgId included. New labels MUST keep the bounded property.
package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Service is the name attached to every vector via the constLabel "service".
// Lower-case, single token.
type Service string

const (
	// ServiceStation is the station process (api, scheduler and hub modules).
	ServiceStation Service = "station"
)

// Registry bundles a *prometheus.Registry with all of the runwisp_* vectors
// pre-registered. Code that wants to record metrics receives a *Registry
// and reads its exported vector fields.
type Registry struct {
	Service Service
	reg     *prometheus.Registry

	HTTPRequests       *prometheus.CounterVec
	HTTPDuration       *prometheus.HistogramVec
	DBQueries          *prometheus.CounterVec
	ExecutionsDispatch *prometheus.CounterVec
	ExecutionsTerminal *prometheus.CounterVec
	HubWSConnections   prometheus.Gauge
	WakeIndexBuckets   *prometheus.GaugeVec

	HubInboundFrames        *prometheus.CounterVec
	HubDispatchSendFailures *prometheus.CounterVec
	HubDaemonErrors         *prometheus.CounterVec

	// OrgDBTime, when set before the process starts serving, receives the
	// duration of every org database call, for per-org accounting that
	// cannot be a label here. Nil by default.
	OrgDBTime func(org string, d time.Duration)
}

// New builds a registry with the runtime collectors (process + go) plus
// every vector declared in vectors.go. Safe to call once per process.
func New(service Service) *Registry {
	r := &Registry{
		Service: service,
		reg:     prometheus.NewRegistry(),
	}
	r.reg.MustRegister(collectors.NewGoCollector())
	r.reg.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	r.registerVectors()
	return r
}

// MustRegister adds extra collectors to the registry, so they are served on
// the same /metrics endpoint as the built-in vectors.
func (r *Registry) MustRegister(cs ...prometheus.Collector) {
	r.reg.MustRegister(cs...)
}

// Gatherer exposes the underlying registry for promhttp.HandlerFor.
func (r *Registry) Gatherer() prometheus.Gatherer {
	return r.reg
}
