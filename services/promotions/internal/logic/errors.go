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

// ErrorHandler renders a logic-layer apiError as its real HTTP status;
// non-apiError keeps go-zero's default 400 (param parsing, etc.).
func ErrorHandler(_ context.Context, err error) (int, any) {
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr != nil {
		return apiErr.code, apiErr.message
	}
	return http.StatusBadRequest, err.Error()
}
