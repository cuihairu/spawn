package logic

import (
	"context"
	"errors"
	"net/http"
)

type apiError struct {
	code    int
	message string
}

func (e *apiError) Error() string   { return e.message }
func (e *apiError) StatusCode() int { return e.code }

func newAPIError(code int, message string) error {
	return &apiError{code: code, message: message}
}

// NewAPIError is exported for the handler layer to construct business errors
// carrying a real status code (used by callback signature verification entry
// points that bypass httpx.Parse).
func NewAPIError(code int, message string) error {
	return newAPIError(code, message)
}

// ErrorHandler renders a logic-layer apiError with its real HTTP status;
// non-apiError keeps the go-zero default 400 (parameter parsing and the like).
func ErrorHandler(_ context.Context, err error) (int, any) {
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr != nil {
		return apiErr.code, apiErr.message
	}
	return http.StatusBadRequest, err.Error()
}
