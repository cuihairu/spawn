package client

// CLN-004: error classification / backoff / retry-decision core moved up to pkg/resilience;
// historical internal-name aliases and thin wrappers remain here; client behavior matches prior versions.

import (
	"time"

	"github.com/tappi/tappi/pkg/resilience"
)

// errorKind classifies a call failure, deciding whether to retry and whether it counts toward the breaker.
type errorKind = resilience.Kind

const (
	// kindTransient transient errors: network errors, 5xx, 429, business error codes — retryable and counted toward the breaker.
	kindTransient = resilience.KindTransient
	// kindBadRequest client-side errors (4xx except 429) — not retried, not counted toward the breaker (the service itself is reachable).
	kindBadRequest = resilience.KindBadRequest
	// kindCanceled caller context canceled/timed out — not retried, not counted toward the breaker.
	kindCanceled = resilience.KindCanceled
	// kindContract response contract violations (parse failures, unrecognized body) — not retried, counted toward the breaker.
	kindContract = resilience.KindContract
)

// callError is a call failure carrying its classification (built via pkg/resilience.NewError).
type callError = resilience.KindError

// statusKind classifies an error by HTTP status code.
// 5xx and 429 are treated as transient service faults (retryable); other 4xx are request-side errors.
func statusKind(status int) errorKind {
	return resilience.StatusKind(status)
}

// retryConfig holds retry parameters.
type retryConfig = resilience.RetryConfig

// backoffDelay returns the backoff duration after the failedAttempts-th failure (deterministic exponential backoff).
func backoffDelay(r retryConfig, failedAttempts int) time.Duration {
	return r.BackoffDelay(failedAttempts)
}

// isRetryable reports whether an error is worth retrying.
func isRetryable(err error) bool {
	return resilience.IsRetryable(err)
}

// reportBreaker reports to the breaker according to the error classification:
// the service's own faults count as failures; 4xx and context cancellation are request-side problems that do not affect service health,
// so report success to release the half-open probe slot (keeping probes from getting stuck on request-side errors).
func reportBreaker(b *Breaker, err error) {
	resilience.ReportBreaker(b, err)
}

// clientOptions holds client injectables (for tests).
type clientOptions struct {
	retry   retryConfig
	breaker *Breaker
	sleep   func(time.Duration)
	metrics *clientMetrics // when nil, defaultMetrics registered on the default registry is used
}

// defaultClientOptions returns the default breaker and retry parameters.
func defaultClientOptions() clientOptions {
	return clientOptions{
		retry: retryConfig{
			MaxAttempts: defaultMaxAttempts,
			BaseDelay:   defaultBaseDelay,
			MaxDelay:    defaultMaxDelay,
		},
		breaker: NewBreaker(defaultMaxFailures, defaultCooldown),
		sleep:   nil, // the constructor falls back to time.Sleep
	}
}
