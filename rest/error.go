package rest

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"

	"github.com/Cappucci-no/luna/validation"
)

var ErrResponseCommitted = errors.New("rest: response already committed")

var ErrResponseFinalizing = errors.New("rest: response is finalizing")

var errNoErrorReply = errors.New("rest: error handler declared no reply")

var (
	errNotFound             = &httpError{code: http.StatusNotFound}
	errMethodNotAllowed     = &httpError{code: http.StatusMethodNotAllowed}
	errUnsupportedMediaType = &httpError{code: http.StatusUnsupportedMediaType}
)

type (
	ErrorHandler func(c *Context, err error) error

	Errors struct {
		rules   []errorRule
		handler ErrorHandler
	}

	errorRule struct {
		target error
		status int
		render ErrorHandler
	}

	httpError struct {
		code int
		err  error
	}

	invalidBody struct {
		Message string            `json:"message"`
		Errors  validation.Errors `json:"errors"`
	}

	statusBody struct {
		Message string `json:"message"`
	}

	reportedError struct {
		error
	}
)

func (e *httpError) Error() string   { return http.StatusText(e.code) }
func (e *httpError) Unwrap() error   { return e.err }
func (e *httpError) StatusCode() int { return e.code }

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

func (e *Errors) Default(handler ErrorHandler) *Errors {
	if handler == nil {
		panic("rest: default error handler is nil")
	}

	e.handler = handler

	return e
}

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

	if e.handler != nil {
		return e.handler(c, err)
	}

	return DefaultErrorHandler(c, err)
}

func DefaultErrorHandler(c *Context, err error) error {
	code, err := statusOf(err)

	if c.Committed() {
		return ErrResponseCommitted
	}

	c.Response.writer.Header().Del("Content-Length")

	if invalid, ok := errors.AsType[validation.Errors](err); ok {
		return c.Status(http.StatusUnprocessableEntity).JSON(invalidBody{
			Message: "The given data was invalid.",
			Errors:  invalid,
		})
	}

	return c.Status(code).JSON(statusBody{Message: http.StatusText(code)})
}

var errTimeout = &httpError{code: http.StatusServiceUnavailable, err: context.DeadlineExceeded}

func statusOf(err error) (int, error) {
	if errors.Is(err, context.DeadlineExceeded) {
		return errTimeout.code, errTimeout.err
	}

	he, ok := errors.AsType[*httpError](err)
	if !ok {
		return http.StatusInternalServerError, err
	}

	if he.err != nil {
		return he.code, he.err
	}

	return he.code, err
}

func bindError(err error) error {
	if _, ok := errors.AsType[*json.InvalidUnmarshalError](err); ok {
		return err
	}
	if _, ok := errors.AsType[*xml.UnsupportedTypeError](err); ok {
		return err
	}

	if _, ok := errors.AsType[*http.MaxBytesError](err); ok ||
		errors.Is(err, ErrTooManyFields) ||
		errors.Is(err, ErrTooManyFiles) ||
		errors.Is(err, ErrUploadsTooLarge) {
		return &httpError{code: http.StatusRequestEntityTooLarge, err: err}
	}

	if e, ok := errors.AsType[net.Error](err); ok {
		if e.Timeout() {
			return &httpError{code: http.StatusRequestTimeout, err: err}
		}
		return err
	}

	return &httpError{code: http.StatusBadRequest, err: err}
}

func newErrors(configure func(*Errors)) *Errors {
	table := new(Errors)
	if configure != nil {
		configure(table)
	}

	return &Errors{rules: slices.Clone(table.rules), handler: table.handler}
}

func logError(c *Context, message string, err error) {
	if _, reported := errors.AsType[reportedError](err); reported {
		return
	}

	slog.ErrorContext(c.Req.Context(), message,
		"method", c.Req.Method(), "path", c.Req.Path(), "error", err)
}

func logHandlerFailure(c *Context, err, handlerErr error) {
	slog.ErrorContext(c.Req.Context(), "error handler failed",
		"method", c.Req.Method(),
		"path", c.Req.Path(),
		"error", err,
		"handler_error", handlerErr)
}
