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

func (e *apiError) Error() string {
	return e.message
}

func (e *apiError) StatusCode() int {
	return e.code
}

func newAPIError(code int, message string) error {
	return &apiError{code: code, message: message}
}

// NewAPIError is exported for the handler layer to build business errors with real status codes:
// for entry points that bypass httpx.Parse, such as multipart parsing (GP-105 package upload).
func NewAPIError(code int, message string) error {
	return newAPIError(code, message)
}

// ErrorHandler renders the logic-layer apiError status code as the real HTTP status;
// registered by main via httpx.SetErrorHandlerCtx so 404/500 semantics take effect.
// Non-apiError inputs (parameter parsing etc.) keep go-zero's default 400 semantics.
func ErrorHandler(_ context.Context, err error) (int, any) {
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr != nil {
		return apiErr.code, apiErr.message
	}
	return http.StatusBadRequest, err.Error()
}
