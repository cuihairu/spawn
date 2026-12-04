package resilience

import (
	"time"
)

// DefaultRetryConfig returns the default retry parameters (matching the content-service prototype).
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		MaxAttempts: DefaultMaxAttempts,
		BaseDelay:   DefaultBaseDelay,
		MaxDelay:    DefaultMaxDelay,
	}
}

// Default retry parameters.
const (
	DefaultMaxAttempts = 3                      // max attempts per call (including the first)
	DefaultBaseDelay   = 100 * time.Millisecond // base retry backoff
	DefaultMaxDelay    = time.Second            // retry backoff cap
)

// RetryConfig holds retry parameters.
type RetryConfig struct {
	MaxAttempts int // total attempts (including the first)
	BaseDelay   time.Duration
	MaxDelay    time.Duration // <=0 means no cap
}

// Normalize sanitizes invalid parameters: attempts <1 become 1, negative delays become zero.
func (r RetryConfig) Normalize() RetryConfig {
	if r.MaxAttempts < 1 {
		r.MaxAttempts = 1
	}
	if r.BaseDelay < 0 {
		r.BaseDelay = 0
	}
	if r.MaxDelay < 0 {
		r.MaxDelay = 0
	}
	return r
}

// BackoffDelay returns the backoff duration after the failedAttempts-th
// failure: base * 2^(n-1), capped at maxDelay.
// Deterministic exponential backoff (no jitter), so it can be tested precisely.
func (r RetryConfig) BackoffDelay(failedAttempts int) time.Duration {
	if r.BaseDelay <= 0 || failedAttempts < 1 {
		return 0
	}

	d := r.BaseDelay
	for i := 1; i < failedAttempts; i++ {
		d *= 2
		if r.MaxDelay > 0 && d >= r.MaxDelay {
			return r.MaxDelay
		}
	}
	if r.MaxDelay > 0 && d > r.MaxDelay {
		return r.MaxDelay
	}
	return d
}

// IsRetryable reports whether an error is worth retrying (only transient errors are retryable).
func IsRetryable(err error) bool {
	return KindOf(err) == KindTransient
}

// ReportBreaker reports an error to the circuit breaker by kind:
// service-side faults (transient errors and contract violations) count as
// failures; 4xx and context cancellation are caller-side problems that do not
// affect service health, and are reported as success to release the half-open
// probe slot (so the probe cannot get stuck on caller-side errors).
func ReportBreaker(b *Breaker, err error) {
	switch KindOf(err) {
	case KindBadRequest, KindCanceled:
		b.Success()
	default:
		b.Failure()
	}
}
