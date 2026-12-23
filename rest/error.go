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

	if err := c.response.prepareError(err, code); err != nil {
		return err
	}

	if render == nil {
		render = e.Render
	}
	if render == nil {
		render = DefaultErrorHandler
	}

	return unwrapReply(render(c, err))
}

// DefaultErrorHandler renders a safe JSON response, preserving a resolved mapping.
//
//	return rest.DefaultErrorHandler(c, err)
func DefaultErrorHandler(c *Context, err error) error {
	if c.response.phase != phaseError {
		if err := c.response.prepareError(err, 0); err != nil {
			return err
		}
	}

	return renderDefaultError(c, err)
}

func renderDefaultError(c *Context, err error) error {
	code := c.response.StatusCode()
	body := errorBody{Message: http.StatusText(code)}
	if code == http.StatusUnprocessableEntity {
		if invalid, ok := errors.AsType[validation.Errors](err); ok {
			body.Message = "The given data was invalid."
			body.Errors = invalid
		}
	}

	return c.Status(code).JSON(body).err
}

// prepareError applies the mapping or resolves the status from the error chain.
func (r *response) prepareError(err error, code int) error {
	switch r.phase {
	case phaseCommitted:
		return ErrResponseCommitted
	case phaseFinalizing:
		return ErrResponseFinalizing
	}

	if code == 0 {
		code = statusOf(err)
	}
	r.reset(true)
	r.phase = phaseError
	r.pending.status = code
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

// handledError marks an error tree whose response has already been rendered.
// It keeps the original tree observable through the standard error APIs.
type handledError struct {
	err error
}

func (e *handledError) Error() string {
	return e.err.Error()
}

func (e *handledError) Unwrap() error {
	return e.err
}

// boundary normalizes returned errors and recovers panics at one composed
// layer before control returns to an outer middleware.
func (k *Kernel) boundary(c *Context, stage string, fn func() error) error {
	err := k.run(c, stage, fn)
	if err := c.response.result.err; err != nil {
		return err
	}
	if err == nil {
		return nil
	}
	if failure, ok := err.(*panicFailure); ok {
		return k.recoverFailure(c, failure)
	}

	return k.normalize(c, err)
}

func (k *Kernel) recoverFailure(c *Context, failure *panicFailure) error {
	if err := c.response.prepareError(failure, http.StatusInternalServerError); err != nil {
		return k.errorHandlerFailed(c, failure, err)
	}
	if err := renderDefaultError(c, failure); err != nil {
		return k.errorHandlerFailed(c, failure, err)
	}
	k.report(c, failure)
	if c.response.Committed() {
		return c.response.terminate(failure)
	}

	return &handledError{err: failure}
}

func (k *Kernel) normalize(c *Context, err error) error {
	unhandled := unhandledError(err)
	if unhandled == nil {
		return err
	}

	if c.response.Committed() {
		k.report(c, unhandled)
		return c.response.terminate(err)
	}

	handlerErr := k.run(c, "error handler panic", func() error {
		return k.Errors.Handle(c, unhandled)
	})
	if handlerErr == nil && c.response.phase == phaseError {
		handlerErr = errNoErrorReply
	}
	if handlerErr != nil {
		return k.errorHandlerFailed(c, unhandled, handlerErr)
	}

	if c.response.StatusCode() >= http.StatusInternalServerError {
		k.report(c, unhandled)
	}
	if c.response.Committed() {
		return c.response.terminate(err)
	}

	return &handledError{err: err}
}

func (k *Kernel) errorHandlerFailed(c *Context, original, handlerErr error) error {
	k.logBoundaryFailure(c, "error handler failed", "handler_error", original, handlerErr)
	k.reportToHook(c, original)
	k.reportToHook(c, handlerErr)

	return c.response.terminate(errors.Join(original, handlerErr))
}

func (r *response) terminate(err error) error {
	r.result.err = err
	return err
}

// unhandledError returns only the parts of err outside handledError subtrees.
// Wrappers around entirely new errors keep their original identity; mixed
// trees contain only their new branches.
func unhandledError(err error) error {
	part, _ := collectUnhandled(err)
	return part
}

// collectUnhandled returns the unhandled portion of err and whether the tree
// contained a handled subtree.
func collectUnhandled(err error) (error, bool) {
	if err == nil {
		return nil, false
	}
	switch err.(type) {
	case *handledError:
		return nil, true
	}

	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var parts []error
		processed := false
		for _, child := range joined.Unwrap() {
			part, handled := collectUnhandled(child)
			processed = processed || handled
			if part != nil {
				parts = append(parts, part)
			}
		}
		if !processed {
			if len(parts) == 0 {
				return nil, false
			}
			return err, false
		}
		switch len(parts) {
		case 0:
			return nil, true
		case 1:
			return parts[0], true
		default:
			return errors.Join(parts...), true
		}
	}

	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		child := wrapped.Unwrap()
		if child == nil {
			return err, false
		}
		part, handled := collectUnhandled(child)
		if !handled {
			return err, false
		}
		return part, true
	}

	return err, false
}
