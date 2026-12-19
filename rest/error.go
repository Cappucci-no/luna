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
		rules []errorRule

		// Render handles errors without a matching RenderFor rule.
		// A nil Render uses the DefaultErrorHandler.
		Render ErrorHandler

		// Ignore determines if an error should be ignored.
		Ignore func(error) bool

		// Report reports errors.
		Report func(context.Context, error)
	}

	// Error carries a standard 4xx or 5xx HTTP status and an optional cause.
	// The default response never exposes the cause.
	//
	//	return rest.Error{Status: http.StatusForbidden, Err: err}
	Error struct {
		Status int
		Err    error
	}

	errorRule struct {
		target error
		status int
		render ErrorHandler
	}

	errorBody struct {
		Message string            `json:"message"`
		Errors  validation.Errors `json:"errors,omitempty"`
	}
)

// Error return the HTTP status text.
func (e Error) Error() string   { 
	return http.StatusText(e.Status)
}

// Unwrap returns the underlying error.
func (e Error) Unwrap() error   {
	return e.Err
}

// StatusCode returns the HTTP status code.
func (e Error) StatusCode() int {
	return e.Status
}

// Map assigns a status without choosing the response format.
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

// RenderFor selects a renderer for matching errors, including wrapped errors.
//
//	e.RenderFor(ErrConflict, renderConflict)
func (e *Errors) RenderFor(target error, render ErrorHandler) *Errors {
	if target == nil {
		panic("rest: error mapping target is nil")
	}
	if render == nil {
		panic("rest: error renderer is nil")
	}

	e.rules = append(e.rules, errorRule{target: target, render: render})

	return e
}

// Handle resolves the first matching status and renderer independently.
// The renderer receives the original error and may override the status.
//
//	err := policy.Handle(c, cause)
func (e *Errors) Handle(c *Context, err error) error {
	var code int
	var render ErrorHandler
	for _, rule := range e.rules {
		if !errors.Is(err, rule.target) {
			continue
		}
		if code == 0 {
			code = rule.status
		}
		if render == nil {
			render = rule.render
		}
		if code != 0 && render != nil {
			break
		}
	}

	if err := c.Response.prepareError(err, code); err != nil {
		return err
	}

	if render == nil {
		render = e.Render
	}
	if render == nil {
		render = DefaultErrorHandler
	}

	return render(c, err)
}

// DefaultErrorHandler renders a safe JSON response, preserving a resolved mapping.
//
//	return rest.DefaultErrorHandler(c, err)
func DefaultErrorHandler(c *Context, err error) error {
	if c.Response.phase != phaseError {
		if err := c.Response.prepareError(err, 0); err != nil {
			return err
		}
	}

	body := errorBody{Message: http.StatusText(c.Response.status)}

	code := c.StatusCode()
	if code == http.StatusUnprocessableEntity {
		if invalid, ok := errors.AsType[validation.Errors](err); ok {
			body.Message = "The given data was invalid."
			body.Errors = invalid
		}
	}

	return c.JSON(body)
}

// prepareError applies the mapping or resolves the status from the error chain.
func (r *Response) prepareError(err error, code int) error {
	switch r.phase {
	case phaseCommitted:
		return ErrResponseCommitted
	case phaseFinalizing:
		return ErrResponseFinalizing
	}

	if code == 0 {
		code = statusOf(err)
	}
	r.reset()
	r.phase = phaseError
	r.status = code
	return nil
}

func validErrorStatus(code int) bool {
	return code >= http.StatusBadRequest && code < 600 && http.StatusText(code) != ""
}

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
