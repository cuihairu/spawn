// Package resilience provides the unified cross-service client resilience
// abstraction (CLN-004): circuit breaker, error classification, exponential
// backoff retry, and the call loop.
// The prototype was the content-service client for game-catalog
// (services/content-service/client, the retry/breaker/metrics trio), extracted
// into a service-agnostic common core shared by every service's cross-service
// clients.
//
// Semantics match the prototype:
//   - The breaker uses a consecutive-failure count (a deterministic
//     approximation of "100% failure rate within the window"), for precise testing;
//   - Backoff carries no jitter (deterministic exponential backoff), for precise testing;
//   - Errors are classified by Kind: transient errors are retryable and count
//     toward the breaker; 4xx (except 429) and context cancellation are neither
//     retried nor counted toward the breaker; contract violations are not
//     retried but do count toward it.
package resilience

import (
	"net/http"
)

// Kind classifies call failures, deciding whether they are retried and whether they count toward the breaker.
type Kind int

const (
	// KindTransient transient error: network errors, 5xx, 429, business error
	// codes - retryable and counted toward the breaker.
	KindTransient Kind = iota
	// KindBadRequest client-side error (4xx except 429) - not retried, not
	// counted toward the breaker (the service itself is reachable).
	KindBadRequest
	// KindCanceled caller context cancellation/timeout - not retried, not
	// counted toward the breaker.
	KindCanceled
	// KindContract response contract violation (parse failure, unrecognized
	// body) - not retried, counted toward the breaker.
	KindContract
)

// KindUnknown is what KindOf returns for non-KindError errors.
const KindUnknown Kind = -1

func (k Kind) String() string {
	switch k {
	case KindTransient:
		return "transient"
	case KindBadRequest:
		return "bad_request"
	case KindCanceled:
		return "canceled"
	case KindContract:
		return "contract"
	default:
		return "unknown"
	}
}

// KindError is a call failure carrying its error kind.
type KindError struct {
	Kind  Kind
	msg   string
	cause error
}

func (e *KindError) Error() string { return e.msg }

// Unwrap exposes the wrapped underlying error (errors.Is/As traverse the chain).
func (e *KindError) Unwrap() error { return e.cause }

// NewError builds a call failure carrying a kind.
func NewError(kind Kind, msg string) *KindError {
	return &KindError{Kind: kind, msg: msg}
}

// WrapError builds a call failure carrying a kind and an underlying cause (preserving the errors.Is/As chain).
func WrapError(kind Kind, cause error, msg string) *KindError {
	return &KindError{Kind: kind, msg: msg, cause: cause}
}

// KindOf extracts an error's kind; non-KindError errors return KindUnknown.
func KindOf(err error) Kind {
	if callErr, ok := err.(*KindError); ok {
		return callErr.Kind
	}
	return KindUnknown
}

// StatusKind classifies an error by HTTP status code.
// 5xx and 429 are treated as transient service faults (retryable); all other
// 4xx are treated as caller-side errors.
func StatusKind(status int) Kind {
	if status == http.StatusTooManyRequests || status >= http.StatusInternalServerError {
		return KindTransient
	}
	return KindBadRequest
}

// Result is the final outcome classification of a call (for consumers to wire metrics).
type Result string

// Result classification labels.
const (
	ResultSuccess     Result = "success"
	ResultBreakerOpen Result = "breaker_open"
	ResultTransient   Result = "transient_error"
	ResultBadRequest  Result = "bad_request"
	ResultCanceled    Result = "canceled"
	ResultContract    Result = "contract_error"
	ResultUnknown     Result = "unknown_error"
)

// ResultOf maps a call error to its final result classification.
func ResultOf(err error) Result {
	switch KindOf(err) {
	case KindTransient:
		return ResultTransient
	case KindBadRequest:
		return ResultBadRequest
	case KindCanceled:
		return ResultCanceled
	case KindContract:
		return ResultContract
	default:
		return ResultUnknown
	}
}
