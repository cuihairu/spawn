package client

// CLN-004: the breaker core moved up to pkg/resilience (unified with retry/error classification);
// type aliases and metric wiring remain here; client behavior matches prior versions.

import (
	"time"

	"github.com/tappi/tappi/pkg/resilience"
)

// Breaker is a consecutive-failure-count based circuit breaker (shared pkg/resilience implementation).
type Breaker = resilience.Breaker

// breakerState is the breaker state (historical internal name; alias kept to limit churn).
type breakerState = resilience.State

const (
	// stateClosed closed: requests pass through normally.
	stateClosed = resilience.StateClosed
	// stateOpen open: requests fail fast without making real calls.
	stateOpen = resilience.StateOpen
	// stateHalfOpen half-open: after cooldown, a single probe request is allowed.
	stateHalfOpen = resilience.StateHalfOpen
)

// NewBreaker creates a breaker; maxFailures < 1 is treated as 1.
func NewBreaker(maxFailures int, cooldown time.Duration) *Breaker {
	return resilience.NewBreaker(maxFailures, cooldown)
}

// breakerStateValue returns the gauge semantic value of a state: 0=closed 1=half-open 2=open.
func breakerStateValue(s breakerState) float64 {
	return s.MetricValue()
}
