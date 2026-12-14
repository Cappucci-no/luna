package rest

import (
	"errors"
	"net/http"

	"github.com/Cappucci-no/luna/validation"
)

// ErrResponseCommitted reports an attempt to change a response that was already
// sent or hijacked.
var ErrResponseCommitted = errors.New("rest: response already committed")

// These framework errors carry no request-specific cause and are immutable.
var (
	errNotFound             = &httpError{code: http.StatusNotFound}
	errMethodNotAllowed     = &httpError{code: http.StatusMethodNotAllowed}
	errUnsupportedMediaType = &httpError{code: http.StatusUnsupportedMediaType}
)

type (
	// ErrorHandler converts an unhandled error to an HTTP response. Configure it
	// before serving. It receives a non-nil error and is never invoked recursively.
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
)

func (e *httpError) Error() string   { return http.StatusText(e.code) }
func (e *httpError) Unwrap() error   { return e.cause }
func (e *httpError) StatusCode() int { return e.code }

// DefaultErrorHandler exposes only framework HTTP messages. Ordinary errors,
// including application errors implementing StatusCode, produce a generic 500.
// Custom handlers can use errors.Is/As and delegate here for everything else.
// err must be non-nil.
func DefaultErrorHandler(c *Context, err error) {
	code, err := statusOf(err)

	if c.Response.writer.Committed() {
		logError(c, "request failed after response commitment", err)
		return
	}

	// A validation failure renders as 422 with the field messages, matching the
	// conventional {"message": ..., "errors": {field: [messages]}} shape.
	if invalid, ok := errors.AsType[validation.Errors](err); ok {
		writeInvalid(c, invalid)
		return
	}

	if code >= http.StatusInternalServerError {
		logError(c, "request failed", err)
	}

	writeStatus(c, code)
}

// statusOf returns the HTTP code and underlying cause of err.
func statusOf(err error) (int, error) {
	if he, ok := errors.AsType[*httpError](err); ok {
		if he.cause != nil {
			return he.code, he.cause
		}

		return he.code, err
	}

	return http.StatusInternalServerError, err
}

// writeInvalid sends a 422 carrying the field messages.
func writeInvalid(c *Context, invalid validation.Errors) {
	delContentLength(c)
	c.Status(http.StatusUnprocessableEntity).JSON(invalidBody{
		Message: "The given data was invalid.",
		Errors:  invalid,
	})
}

// writeStatus sends an empty status message body for code.
func writeStatus(c *Context, code int) {
	delContentLength(c)
	c.Status(code).JSON(statusBody{Message: http.StatusText(code)})
}

// delContentLength removes any stale length from the writer and explicit headers
// before a new error body is written.
func delContentLength(c *Context) {
	c.Response.writer.Header().Del("Content-Length")
	delete(c.Response.explicit, "Content-Length")
}

// logError records err with the request method and path.
func logError(c *Context, message string, err error) {
	c.Req.kernel.logger.ErrorContext(c.Req.Context(), message,
		"method", c.Req.Method(), "path", c.Req.Path(), "error", err)
}
