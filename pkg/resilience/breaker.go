package resilience

import (
	"sync"
	"time"
)

// State is the circuit breaker state.
type State int

const (
	// StateClosed closed: requests pass through normally.
	StateClosed State = iota
	// StateHalfOpen half-open: after the cooldown elapses, a single probe request is admitted.
	StateHalfOpen
	// StateOpen open: requests fail fast and no real call is made.
	StateOpen
)

func (s State) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateHalfOpen:
		return "half_open"
	case StateOpen:
		return "open"
	default:
		return "unknown"
	}
}

// MetricValue returns the metric semantic value of the state: 0=closed 1=half-open 2=open (gauge convention).
func (s State) MetricValue() float64 {
	switch s {
	case StateOpen:
		return 2
	case StateHalfOpen:
		return 1
	default:
		return 0
	}
}

// Breaker is a circuit breaker based on consecutive failure count.
// After maxFailures consecutive failures it enters open; once the cooldown
// elapses it transitions to half-open, where only one probe request is
// admitted - success restores closed, failure re-opens it.
// It uses a consecutive-failure count rather than a windowed failure rate,
// which is equivalent to a deterministic approximation of "100% failure rate
// within the window", making precise testing and failure reproduction easy.
type Breaker struct {
	mu sync.Mutex
	// now is an injectable clock, letting tests advance the cooldown.
	now func() time.Time

	maxFailures int
	cooldown    time.Duration

	state     State
	failures  int
	openSince time.Time
	probing   bool // whether a probe request is already in flight while half-open

	// onTransition is the state transition callback (invoked outside the lock),
	// used for side effects such as metric export.
	onTransition func(from, to State)
}

// DefaultMaxFailures / DefaultCooldown are the default circuit breaker parameters (matching the content-service prototype).
const (
	DefaultMaxFailures = 3
	DefaultCooldown    = 5 * time.Second
)

// NewBreaker creates a circuit breaker; maxFailures < 1 is treated as 1.
func NewBreaker(maxFailures int, cooldown time.Duration) *Breaker {
	if maxFailures < 1 {
		maxFailures = 1
	}
	if cooldown < 0 {
		cooldown = 0
	}
	return &Breaker{
		now:         time.Now,
		maxFailures: maxFailures,
		cooldown:    cooldown,
		state:       StateClosed,
	}
}

// SetOnTransition sets the state transition callback (for side effects such as metric export).
func (b *Breaker) SetOnTransition(cb func(from, to State)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.onTransition = cb
}

// SetNow injects a clock (for tests to advance the cooldown).
func (b *Breaker) SetNow(fn func() time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = fn
}

// State returns the current state (for observation and test assertions).
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

// Allow reports whether a request may be made.
// It rejects while open and before the cooldown elapses; once the cooldown
// ends it transitions to half-open and admits a probe request; in half-open
// it rejects all other requests while a probe is in flight.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	prevState := b.state
	var transition State
	transitioned := false
	allowed := false

	switch b.state {
	case StateClosed:
		allowed = true
	case StateOpen:
		if b.now().Before(b.openSince.Add(b.cooldown)) {
			b.mu.Unlock()
			return false
		}
		// Cooldown elapsed: enter half-open and admit one probe request.
		b.state = StateHalfOpen
		b.probing = true
		allowed = true
		transition, transitioned = StateHalfOpen, true
	default: // StateHalfOpen
		if !b.probing {
			b.probing = true
			allowed = true
		}
	}
	cb := b.onTransition
	b.mu.Unlock()

	if transitioned && cb != nil {
		cb(prevState, transition)
	}
	return allowed
}

// Success records a success: in closed it resets the consecutive failure count; in half-open it restores closed.
func (b *Breaker) Success() {
	b.mu.Lock()
	prevState := b.state
	b.probing = false
	b.failures = 0
	var transition State
	transitioned := false
	if b.state == StateHalfOpen {
		b.state = StateClosed
		transition, transitioned = StateClosed, true
	}
	cb := b.onTransition
	b.mu.Unlock()

	if transitioned && cb != nil {
		cb(prevState, transition)
	}
}

// Failure records a failure: in closed it accumulates consecutive failures and
// transitions to open once the threshold is reached; in half-open a failed
// probe transitions straight back to open.
func (b *Breaker) Failure() {
	b.mu.Lock()
	prevState := b.state
	b.probing = false
	var transition State
	transitioned := false
	switch b.state {
	case StateHalfOpen:
		b.state = StateOpen
		b.openSince = b.now()
		transition, transitioned = StateOpen, true
	case StateClosed:
		b.failures++
		if b.failures >= b.maxFailures {
			b.state = StateOpen
			b.openSince = b.now()
			transition, transitioned = StateOpen, true
		}
	}
	cb := b.onTransition
	b.mu.Unlock()

	if transitioned && cb != nil {
		cb(prevState, transition)
	}
}
