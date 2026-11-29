package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Cross-service call metrics (content-service specific)
var (
	// GameCatalogClientCallsTotal records the total number of calls to the
	// game-catalog service
	// label: method (GetGameById), status (success/timeout/circuit_open/retry_exhausted/parse_error)
	GameCatalogClientCallsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "content_game_catalog_client_calls_total",
			Help: "Total number of calls to game-catalog service",
		},
		[]string{"method", "status"},
	)

	// GameCatalogClientCallDurationSeconds records cross-service call latency
	// (seconds)
	// label: method (GetGameById)
	GameCatalogClientCallDurationSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "content_game_catalog_client_call_duration_seconds",
			Help:    "Latency of calls to game-catalog service in seconds",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"method"},
	)

	// CircuitBreakerState current state of the circuit breaker
	// (0=closed, 1=half-open, 2=open)
	// label: name (game_catalog)
	CircuitBreakerState = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "content_circuit_breaker_state",
			Help: "Current state of circuit breaker (0=closed, 1=half-open, 2=open)",
		},
		[]string{"name"},
	)

	// CircuitBreakerTransitionsTotal total number of circuit breaker state
	// transitions
	// label: name (game_catalog), from_state, to_state
	CircuitBreakerTransitionsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "content_circuit_breaker_transitions_total",
			Help: "Total number of circuit breaker state transitions",
		},
		[]string{"name", "from_state", "to_state"},
	)
)

const (
	// Circuit breaker state constants (corresponding to the Gauge values,
	// matching the mapping in client/metrics.go)
	CircuitStateClosed   = 0
	CircuitStateHalfOpen = 1
	CircuitStateOpen     = 2
)
