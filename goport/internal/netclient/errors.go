package netclient

import "errors"

// ErrorKind says why a request failed, so the UI can show a specific message for each.
type ErrorKind string

// The error kinds, matching src/shared/types.ts.
const (
	RateLimited    ErrorKind = "rate_limited"
	NotFound       ErrorKind = "not_found"
	Timeout        ErrorKind = "timeout"
	BlockedHost    ErrorKind = "blocked_host"
	TooLarge       ErrorKind = "too_large"
	NetworkDown    ErrorKind = "network_down"
	ServerError    ErrorKind = "server_error"
	BadResponse    ErrorKind = "bad_response"
	Cancelled      ErrorKind = "cancelled"
	InvalidRequest ErrorKind = "invalid_request"
)

// AppError is the plain-data error sent to the UI. Its JSON matches the TypeScript AppError.
type AppError struct {
	Kind         ErrorKind `json:"kind"`
	Message      string    `json:"message"`
	Status       int       `json:"status,omitempty"`
	Host         string    `json:"host,omitempty"`
	RetryAfterMs *int64    `json:"retryAfterMs,omitempty"`
}

// Error implements error.
func (e *AppError) Error() string { return e.Message }

// fail builds an AppError.
func fail(kind ErrorKind, msg string) *AppError { return &AppError{Kind: kind, Message: msg} }

// onHost returns a copy of e with the host set.
func (e *AppError) onHost(host string) *AppError {
	c := *e
	c.Host = host
	return &c
}

// KindOf returns the kind of an AppError inside err, or "" if there is none.
func KindOf(err error) ErrorKind {
	var a *AppError
	if errors.As(err, &a) {
		return a.Kind
	}
	return ""
}

// AsAppError converts any error into an AppError for the UI.
func AsAppError(err error) *AppError {
	var a *AppError
	if errors.As(err, &a) {
		return a
	}
	return fail(BadResponse, err.Error())
}

// errCancelled returns a fresh "cancelled" error.
func errCancelled() *AppError { return fail(Cancelled, "Request cancelled.") }
