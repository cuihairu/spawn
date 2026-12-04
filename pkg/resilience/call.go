package resilience

import (
	"context"
	"errors"
	"time"
)

// ErrBreakerOpen is the error returned to fail fast while the circuit breaker is open.
var ErrBreakerOpen = errors.New("circuit breaker open: fail fast")

// CallOptions holds the injectable pieces of the call loop (for tests and consumer metric wiring).
type CallOptions struct {
	// Retry is the retry configuration; the zero value means one attempt.
	Retry RetryConfig
	// Breaker is the circuit breaker; nil = no breaking (everything is allowed).
	Breaker *Breaker
	// Sleep is the backoff sleep; nil = time.Sleep.
	Sleep func(time.Duration)
	// OnResult is the final-outcome callback (success / breaker_open / the
	// various error kinds), for consumers to hook up Prometheus counters and
	// the like.
	OnResult func(Result)
	// OnRetry is invoked just before a retry is started.
	OnRetry func()
}

// Call is the unified cross-service call loop: breaker check -> single call ->
// retry/breaker reporting per error kind -> exponential backoff. The prototype
// was the call loop of content-service GetGameById.
//
// once performs a single real call; its error must be a *KindError (built via
// NewError/StatusKind) to take part in retry and breaker classification;
// non-KindError errors are treated as unknown errors (not retried, still
// counted toward the breaker).
func Call[T any](ctx context.Context, opts CallOptions, once func(context.Context) (T, error)) (T, error) {
	opts.Retry = opts.Retry.Normalize()
	if opts.Sleep == nil {
		opts.Sleep = time.Sleep
	}
	record := func(r Result) {
		if opts.OnResult != nil {
			opts.OnResult(r)
		}
	}

	// Caller context already unusable: fail immediately, no retry or breaker trip.
	if err := ctx.Err(); err != nil {
		record(ResultCanceled)
		var zero T
		return zero, err
	}

	var lastErr error
	for attempt := 1; attempt <= opts.Retry.MaxAttempts; attempt++ {
		// Breaker check: fail fast while open; in half-open only the probe request is admitted.
		if opts.Breaker != nil && !opts.Breaker.Allow() {
			record(ResultBreakerOpen)
			var zero T
			return zero, ErrBreakerOpen
		}

		value, err := once(ctx)
		if err == nil {
			if opts.Breaker != nil {
				opts.Breaker.Success()
			}
			record(ResultSuccess)
			return value, nil
		}

		lastErr = err
		if opts.Breaker != nil {
			ReportBreaker(opts.Breaker, err)
		}

		if attempt == opts.Retry.MaxAttempts || !IsRetryable(err) {
			record(ResultOf(err))
			var zero T
			return zero, lastErr
		}
		if opts.OnRetry != nil {
			opts.OnRetry()
		}

		// If the context dies during backoff, give up on further retries.
		if delay := opts.Retry.BackoffDelay(attempt); delay > 0 {
			opts.Sleep(delay)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			record(ResultCanceled)
			var zero T
			return zero, ctxErr
		}
	}
	// Every branch inside the loop already returned; this is only a compile-completeness fallback.
	var zero T
	return zero, lastErr
}
