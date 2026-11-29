package client

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/tappi/tappi/pkg/resilience"
	"github.com/tappi/tappi/services/content-service/internal/metrics"
)

// GetGameById result-classification labels.
const (
	resultSuccess      = string(resilience.ResultSuccess)
	resultBreakerOpen  = string(resilience.ResultBreakerOpen)
	resultTransient    = string(resilience.ResultTransient)
	resultBadRequest   = string(resilience.ResultBadRequest)
	resultCanceled     = string(resilience.ResultCanceled)
	resultContractErr  = string(resilience.ResultContract)
	resultUnknownError = string(resilience.ResultUnknown)
)

// clientMetrics holds the cross-service call metrics (ENHANCEMENT #3: Prometheus monitoring of cross-service calls).
// Registered on the go-zero default registry and exposed via the /metrics endpoint; fallback semantics unchanged, observability only.
type clientMetrics struct {
	// requests total call count, classified by result (including breaker fail-fast)
	requests *prometheus.CounterVec
	// retries number of retries triggered by transient errors
	retries prometheus.Counter
	// duration total call duration (including retries and backoff)
	duration prometheus.Histogram
	// breakerState breaker state: 0=closed 1=half-open 2=open
	breakerState prometheus.Gauge
}

// newClientMetrics builds the metric collection and registers it with reg (nil means unregistered, so tests stay fully isolated).
func newClientMetrics(reg prometheus.Registerer) *clientMetrics {
	m := &clientMetrics{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "content_service",
			Subsystem: "gamecatalog_client",
			Name:      "requests_total",
			Help:      "Total game-catalog cross-service calls (including fail-fast), labeled by result.",
		}, []string{"result"}),

		retries: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "content_service",
			Subsystem: "gamecatalog_client",
			Name:      "retries_total",
			Help:      "Retries of game-catalog cross-service calls triggered by transient errors.",
		}),

		duration: prometheus.NewHistogram(prometheus.HistogramOpts{
			Namespace: "content_service",
			Subsystem: "gamecatalog_client",
			Name:      "request_duration_seconds",
			Help:      "Total game-catalog cross-service call duration (including retries and backoff).",
			Buckets:   []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10},
		}),

		breakerState: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "content_service",
			Subsystem: "gamecatalog_client",
			Name:      "breaker_state",
			Help:      "game-catalog client breaker state: 0=closed 1=half-open 2=open.",
		}),
	}

	if reg != nil {
		reg.MustRegister(m.requests, m.retries, m.duration, m.breakerState)
	}
	return m
}

// defaultMetrics is the production default metric collection, registered on the
// prometheus default registry and exposed via the go-zero Prometheus agent's /metrics.
var defaultMetrics = newClientMetrics(prometheus.DefaultRegisterer)

// resultLabel maps a call error to the result-classification label.
func resultLabel(err error) string {
	return string(resilience.ResultOf(err))
}

// statusForInternalMetrics maps an error to the status label of the internal metrics.
func statusForInternalMetrics(err error) string {
	switch resilience.KindOf(err) {
	case resilience.KindTransient:
		return "transient_error"
	case resilience.KindBadRequest:
		return "bad_request"
	case resilience.KindCanceled:
		return "canceled"
	case resilience.KindContract:
		return "parse_error"
	default:
		return "unknown_error"
	}
}

// attachBreakerMetrics reports breaker state transitions to the gauge and internal metrics.
// The callback is invoked synchronously by the Breaker outside its lock and only writes metrics (prometheus types are concurrency-safe).
// For the state-value mapping see GaugeOpts Help: 0=closed 1=half-open 2=open.
func attachBreakerMetrics(b *Breaker, m *clientMetrics) {
	b.SetOnTransition(func(from, to breakerState) {
		v := breakerStateValue(to)
		m.breakerState.Set(v)
		metrics.CircuitBreakerState.WithLabelValues("game_catalog").Set(v)
		metrics.CircuitBreakerTransitionsTotal.WithLabelValues("game_catalog", from.String(), to.String()).Inc()
	})
}
