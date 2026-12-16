package rest

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/Cappucci-no/luna/validation"
)

// ErrResponseCommitted reports an attempt to change a reply that was already sent.
var ErrResponseCommitted = errors.New("rest: response already committed")

// ErrResponseFinalizing reports an attempt to declare a new reply while
// OnResponse callbacks are running or after settlement has completed.
var ErrResponseFinalizing = errors.New("rest: response is finalizing")

// errNoErrorReply makes an ErrorHandler that returns nil without declaring a
// reply fail the same way as one that returns an error.
var errNoErrorReply = errors.New("rest: error handler declared no reply")

// These framework errors carry no request-specific cause and are immutable.
var (
	errNotFound             = &httpError{code: http.StatusNotFound}
	errMethodNotAllowed     = &httpError{code: http.StatusMethodNotAllowed}
	errUnsupportedMediaType = &httpError{code: http.StatusUnsupportedMediaType}
)

type (
	// ErrorHandler converts an unhandled error into a reply. Returning nil accepts
	// its declared reply, which the Mux commits after the handler returns. Returning
	// an error, panicking, or returning nil without declaring a reply makes the Mux
	// discard an uncommitted reply and send a fixed 500; a committed reply aborts
	// the connection. An ErrorHandler is configured before serving, receives a
	// non-nil error, and is never invoked recursively.
	ErrorHandler func(c *Context, err error) error

	// Errors maps domain and application errors to replies. Rules are matched in
	// registration order with errors.Is, and the first match handles the error.
	// Unmatched errors go to DefaultErrorHandler. Configure it in Options.Errors
	// before serving; the Mux copies the rules when it is built.
	Errors struct {
		rules []errorRule
	}

	errorRule struct {
		target error
		status int
		render ErrorHandler
	}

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

// Map renders a matched error as JSON with the status's standard message. The
// message comes from http.StatusText, never from the error, so mapping an error
// does not expose its details. target must be non-nil and status must be a
// standard 4xx or 5xx status; anything else panics during configuration.
func (e *Errors) Map(target error, status int) *Errors {
	if target == nil {
		panic("rest: error mapping target is nil")
	}
	if status < http.StatusBadRequest || status > 599 || http.StatusText(status) == "" {
		panic("rest: error mapping requires a standard 4xx or 5xx status")
	}

	e.rules = append(e.rules, errorRule{target: target, status: status})

	return e
}

// Render registers a custom reply for a matched error. Returning nil accepts
// the declared reply, which the Mux commits after the handler returns. Returning
// an error sends a fixed 500 while uncommitted, or aborts a committed reply.
// target and render must be non-nil; anything else panics during configuration.
func (e *Errors) Render(target error, render ErrorHandler) *Errors {
	if target == nil {
		panic("rest: error mapping target is nil")
	}
	if render == nil {
		panic("rest: error renderer is nil")
	}

	e.rules = append(e.rules, errorRule{target: target, render: render})

	return e
}

// Handle replies to the first rule matching err and delegates unmatched errors
// to DefaultErrorHandler. It has the ErrorHandler signature, so it can be used
// from a custom handler through delegation. err must be non-nil.
func (e *Errors) Handle(c *Context, err error) error {
	for i := range e.rules {
		rule := &e.rules[i]
		if !errors.Is(err, rule.target) {
			continue
		}
		if rule.render != nil {
			return rule.render(c, err)
		}

		return c.Status(rule.status).JSON(statusBody{Message: http.StatusText(rule.status)})
	}

	return DefaultErrorHandler(c, err)
}

// DefaultErrorHandler exposes only framework HTTP messages. Ordinary errors,
// including application errors implementing StatusCode, produce a generic 500.
// A validation error produces 422 with its field failures. It returns the reply
// error; the Mux records the original 5xx error after the handler succeeds.
// err must be non-nil; a committed response returns ErrResponseCommitted.
func DefaultErrorHandler(c *Context, err error) error {
	code, err := statusOf(err)

	if c.Committed() {
		return ErrResponseCommitted
	}

	if invalid, ok := errors.AsType[validation.Errors](err); ok {
		delContentLength(c)
		return c.Status(http.StatusUnprocessableEntity).JSON(invalidBody{
			Message: "The given data was invalid.",
			Errors:  invalid,
		})
	}

	delContentLength(c)
	return c.Status(code).JSON(statusBody{Message: http.StatusText(code)})
}

// errTimeout answers a handler that ran past the deadline of its route. The reply
// reports the cause to the client: the handler stopped because its context expired.
var errTimeout = &httpError{code: http.StatusServiceUnavailable, cause: context.DeadlineExceeded}

// statusOf returns the HTTP code and underlying cause of err.
func statusOf(err error) (int, error) {
	if errors.Is(err, context.DeadlineExceeded) {
		return errTimeout.code, errTimeout.cause
	}

	he, ok := errors.AsType[*httpError](err)
	if !ok {
		return http.StatusInternalServerError, err
	}

	if he.cause != nil {
		return he.code, he.cause
	}

	return he.code, err
}

// newErrors copies the registration into the Mux's immutable runtime table.
func newErrors(configure func(*Errors)) *Errors {
	table := new(Errors)
	if configure != nil {
		configure(table)
	}

	return &Errors{rules: slices.Clone(table.rules)}
}

// delContentLength drops any stale length before a new error body is written.
func delContentLength(c *Context) {
	c.Response.headers().Del("Content-Length")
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

// logHandlerFailure records both the error that entered the error pipeline and
// the failure of the handler that could not reply to it.
func logHandlerFailure(c *Context, err, handlerErr error) {
	slog.ErrorContext(c.Req.Context(), "error handler failed",
		"method", c.Req.Method(),
		"path", c.Req.Path(),
		"error", err,
		"handler_error", handlerErr)
}
