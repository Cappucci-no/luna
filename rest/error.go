package rest

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/Cappucci-no/luna/validation"
)

var (
	errNotFound             error = Error{Status: http.StatusNotFound}
	errMethodNotAllowed     error = Error{Status: http.StatusMethodNotAllowed}
	errUnsupportedMediaType error = Error{Status: http.StatusUnsupportedMediaType}
)

type (
	// ErrorHandler defines the method for handling errors.
	ErrorHandler func(c *Context, err error) error

	// Errors defines the error handling policy.
	Errors struct {
		rules  []errorRule
		render ErrorHandler
	}

	// Error carries a standard 4xx or 5xx HTTP status and an optional cause.
	// The default response never exposes the cause.
	Error struct {
		Status int
		Err    error
	}

	errorRule struct {
		target error
		status int
	}

	errorBody struct {
		Message string            `json:"message"`
		Errors  validation.Errors `json:"errors,omitempty"`
	}
)

// Error returns the HTTP status text.
func (e Error) Error() string {
	return http.StatusText(e.Status)
}

// Unwrap returns the underlying error.
func (e Error) Unwrap() error {
	return e.Err
}

// StatusCode returns the HTTP status code.
func (e Error) StatusCode() int {
	return e.Status
}

// Map assigns a status without choosing the response format.
// It panics if target is nil or status is not a standard 4xx or 5xx status.
//
//	e.Map(ErrConflict, http.StatusConflict)
func (e *Errors) Map(target error, status int) *Errors {
	if target == nil {
		panic("rest: error mapping target is nil")
	}
	if !validErrorStatus(status) {
		panic("rest: error mapping requires a standard 4xx or 5xx status")
	}

	e.rules = append(e.rules, errorRule{target: target, status: status})

	return e
}

// Handler sets the renderer used for errors handled by the policy.
// It panics if handler is nil.
//
//	e.Handler(renderError)
func (e *Errors) Handler(handler ErrorHandler) *Errors {
	if handler == nil {
		panic("rest: error renderer is nil")
	}

	e.render = handler

	return e
}

// Middleware turns the policy into outer middleware around next.
//
//	app := rest.New(rest.Options{Middleware: []rest.Middleware{policy.Middleware()}})
func (e *Errors) Middleware() Middleware {
	return func(c *Context, next Handler) error {
		if err := next(c); err != nil {
			return e.handle(c, err)
		}

		return nil
	}
}

// handle maps the first matching error and renders it with the configured handler.
func (e *Errors) handle(c *Context, err error) error {
	var code int
	for _, rule := range e.rules {
		if errors.Is(err, rule.target) {
			code = rule.status
			break
		}
	}

	if err := c.Resp.prepareError(err, code); err != nil {
		return err
	}

	render := e.render
	if render == nil {
		render = DefaultErrorHandler
	}

	return unwrapReply(render(c, err))
}

// DefaultErrorHandler renders a safe JSON response, preserving a resolved mapping.
//
//	return rest.DefaultErrorHandler(c, err)
func DefaultErrorHandler(c *Context, err error) error {
	if c.Resp.phase != phasePending || c.Resp.result.response != &c.Resp {
		if err := c.Resp.prepareError(err, 0); err != nil {
			return err
		}
	}

	return renderDefaultError(c, err)
}

// renderDefaultError writes the safe JSON body for a prepared error.
func renderDefaultError(c *Context, err error) error {
	code := c.Resp.StatusCode()
	body := errorBody{Message: http.StatusText(code)}
	if code == http.StatusUnprocessableEntity {
		if invalid, ok := errors.AsType[validation.Errors](err); ok {
			body.Message = "The given data was invalid."
			body.Errors = invalid
		}
	}

	return c.Status(code).JSON(body).err
}

// handleUnhandledError replaces any prior reply with a default response for err.
func handleUnhandledError(c *Context, err error) error {
	if err := c.Resp.prepareError(err, 0); err != nil {
		return err
	}

	return renderDefaultError(c, err)
}

// validErrorStatus reports whether code is a standard 4xx or 5xx HTTP status.
func validErrorStatus(code int) bool {
	return code >= http.StatusBadRequest && code < 600 && http.StatusText(code) != ""
}

// statusOf resolves an HTTP status from err.
func statusOf(err error) int {
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusServiceUnavailable
	}
	if _, ok := errors.AsType[validation.Errors](err); ok {
		return http.StatusUnprocessableEntity
	}
	if e, ok := errors.AsType[interface {
		error
		StatusCode() int
	}](err); ok {
		if code := e.StatusCode(); validErrorStatus(code) {
			return code
		}

		return http.StatusInternalServerError
	}

	return requestStatus(err, http.StatusInternalServerError)
}

// requestStatus classifies transport failures shared by binding and raw reads.
func requestStatus(err error, fallback int) int {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok ||
		errors.Is(err, ErrTooManyFields) ||
		errors.Is(err, ErrTooManyFiles) ||
		errors.Is(err, ErrUploadsTooLarge) {
		return http.StatusRequestEntityTooLarge
	}

	if e, ok := errors.AsType[net.Error](err); ok {
		if e.Timeout() {
			return http.StatusRequestTimeout
		}

		return http.StatusInternalServerError
	}

	return fallback
}
