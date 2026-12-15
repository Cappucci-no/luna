package rest

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/Cappucci-no/luna/validation"
)

// ErrResponseCommitted reports an attempt to change a reply that was already sent.
var ErrResponseCommitted = errors.New("rest: response already committed")

// ErrResponseFinalizing reports an attempt to declare a new reply while
// OnResponse callbacks are running or after settlement has completed.
var ErrResponseFinalizing = errors.New("rest: response is finalizing")

// ErrNoEngine reports that a Mux has no engine builder, so it cannot be served.
// The application layer supplies the default engine; a Mux used on its own must
// pass one.
var ErrNoEngine = errors.New("rest: no engine configured")

// ErrInvalidBodyLimit reports a negative request body limit.
var ErrInvalidBodyLimit = errors.New("rest: invalid request body limit")

// ErrNotSupported reports that the serving Engine lacks a requested capability.
// Wrapped failures name the capability, so errors.Is matches this sentinel.
var ErrNotSupported = errors.New("rest: engine does not support the requested capability")

// unsupported wraps ErrNotSupported with the missing capability's name.
func unsupported(capability string) error {
	return fmt.Errorf("%w: %s", ErrNotSupported, capability)
}

// These framework errors carry no request-specific cause and are immutable.
var (
	errNotFound             = &httpError{code: http.StatusNotFound}
	errMethodNotAllowed     = &httpError{code: http.StatusMethodNotAllowed}
	errUnsupportedMediaType = &httpError{code: http.StatusUnsupportedMediaType}
)

type (
	// ErrorHandler converts an unhandled error to a reply. Configure it before
	// serving. It receives a non-nil error and is never invoked recursively.
	ErrorHandler func(c *Context, err error)

	// httpError carries framework HTTP semantics without becoming a business
	// error API.
	httpError struct {
		code  int
		cause error
	}

	// invalidBody is the payload rendered for a validation failure.
	invalidBody struct {
		Message string            `json:"message"`
		Errors  validation.Errors `json:"errors"`
	}

	// statusBody is the payload rendered for a framework HTTP error.
	statusBody struct {
		Message string `json:"message"`
	}

	// reportedError marks a failure the recovery boundary already recorded with its
	// cause and stack. The reply path unwraps it for the status but does not record
	// it a second time, so one failure produces one diagnostic record plus the
	// access row that reports what the client received.
	reportedError struct {
		error
	}
)

func (e *httpError) Error() string   { return http.StatusText(e.code) }
func (e *httpError) Unwrap() error   { return e.cause }
func (e *httpError) StatusCode() int { return e.code }

// DefaultErrorHandler exposes only framework HTTP messages. Ordinary errors,
// including application errors implementing StatusCode, produce a generic 500.
// err must be non-nil.
func DefaultErrorHandler(c *Context, err error) {
	code, err := statusOf(err)

	if c.Committed() {
		logError(c, "request failed after response commitment", err)
		return
	}

	if invalid, ok := errors.AsType[validation.Errors](err); ok {
		delContentLength(c)
		c.Status(http.StatusUnprocessableEntity).JSON(invalidBody{
			Message: "The given data was invalid.",
			Errors:  invalid,
		})

		return
	}

	if code >= http.StatusInternalServerError {
		logError(c, "request failed", err)
	}

	delContentLength(c)
	c.Status(code).JSON(statusBody{Message: http.StatusText(code)})
}

// statusOf returns the HTTP code and underlying cause of err.
func statusOf(err error) (int, error) {
	he, ok := errors.AsType[*httpError](err)
	if !ok {
		return http.StatusInternalServerError, err
	}

	if he.cause != nil {
		return he.code, he.cause
	}

	return he.code, err
}

// delContentLength drops any stale length before a new error body is written.
func delContentLength(c *Context) {
	c.Response.header.Del("Content-Length")
}

// logError records err with the request method and path. A failure already reported
// by the recovery boundary is not repeated: the cause and stack are known, and the
// access row still reports the status the client received.
func logError(c *Context, message string, err error) {
	if _, reported := errors.AsType[reportedError](err); reported {
		return
	}

	slog.ErrorContext(c.Req.Context(), message,
		"method", c.Req.Method(), "path", c.Req.Path(), "error", err)
}
