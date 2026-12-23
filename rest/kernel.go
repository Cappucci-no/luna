package rest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
)

var errNoErrorReply = errors.New("rest: error handler declared no reply")

var ErrInvalidBodyLimit = errors.New("rest: invalid request body limit")

// Kernel is Luna's HTTP core. It owns request acquisition, panic recovery,
// error handling, and final response commitment. Routing is compiled into
// Handler before the Kernel starts serving.
type Kernel struct {
	Config  *Config
	Handler Handler
	Errors  Errors
	Logger  *slog.Logger
	Proxies Proxies
	Views   Views
	Files   fs.FS
	Scope   func(*Request) context.Context
}

var defaultKernelConfig = DefaultConfig()

// New builds a standalone Kernel from functional options. It is a convenience
// over NewRouter, Router.Handler, and a Kernel literal for small services.
func New(options ...Options) *Kernel {
	if len(options) > 1 {
		panic("rest: New accepts at most one Options")
	}

	var opts Options
	if len(options) == 1 {
		opts = options[0]
	}

	config := DefaultConfig()
	if opts.Config != nil {
		opts.Config(&config)
	}
	if err := config.Validate(); err != nil {
		panic(err)
	}
	proxies, err := ParseProxies(opts.Proxies...)
	if err != nil {
		panic(err)
	}

	router := NewRouter()
	if opts.Routes != nil {
		opts.Routes(router)
	}
	handler, err := router.Handler()
	if err != nil {
		panic(err)
	}

	var middleware Chain
	if opts.Middleware != nil {
		opts.Middleware(&middleware)
	}
	if err := validateChain(middleware); err != nil {
		panic(err)
	}

	var policy Errors
	if opts.Errors != nil {
		opts.Errors(&policy)
	}

	return &Kernel{
		Config:  &config,
		Handler: handler.Through(middleware...),
		Errors:  policy,
		Proxies: proxies,
		Views:   opts.Views,
		Files:   opts.Files,
	}
}

func (k *Kernel) config() *Config {
	if k.Config != nil {
		return k.Config
	}

	return &defaultKernelConfig
}

func (k *Kernel) logger() *slog.Logger {
	if k.Logger != nil {
		return k.Logger
	}

	return slog.Default()
}

func (k *Kernel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	handler := k.Handler
	if handler == nil {
		handler = func(*Context) error { return errNotFound }
	}

	config := k.config()
	c := k.acquire(r, w, config)
	defer c.release()

	k.serve(c, handler)
}

func (k *Kernel) serve(c *Context, handler Handler) {
	if k.Scope != nil {
		err := k.run(c, "scope panic", func() error {
			if ctx := k.Scope(&c.Req); ctx != nil {
				c.Req.SetContext(ctx)
			}

			return nil
		})
		if err != nil {
			k.report(c, err)
			k.abort(c)
			return
		}
	}

	err := k.run(c, "handler panic", func() error {
		return handler.handle(c)
	})
	if err != nil {
		if c.response.result.err != nil {
			k.abort(c)
			return
		}
		if unhandledError(err) != nil {
			k.report(c, err)
			k.abort(c)
			return
		}
	}

	if c.response.Committed() {
		return
	}

	err = k.writeResponse(c, "response panic")
	if err == nil {
		return
	}

	if c.response.Committed() {
		k.report(c, err)
		panic(http.ErrAbortHandler)
	}

	if err != nil {
		k.logBoundaryFailure(c, "response failed", "write_error", err, err)
		k.reportToHook(c, err)
	}
	k.fallback(c)
}

func (k *Kernel) writeResponse(c *Context, stage string) error {
	return k.run(c, stage, func() error {
		return c.response.write()
	})
}

func (k *Kernel) abort(c *Context) {
	if c.response.Committed() {
		return
	}

	k.fallback(c)
}

func (k *Kernel) fallback(c *Context) {
	c.response.setFallback()

	if err := k.writeResponse(c, "fallback response panic"); err != nil {
		k.logger().ErrorContext(c.Req.Context(), "fallback response write failed",
			"method", c.Req.Method(), "path", c.Req.Path(), "error", err)
		k.reportToHook(c, err)
		panic(http.ErrAbortHandler)
	}
}

type panicFailure struct {
	stage string
	cause error
	stack []byte
}

func (p *panicFailure) Error() string {
	return fmt.Sprintf("rest: %s: %v", p.stage, p.cause)
}

func (p *panicFailure) Unwrap() error {
	return p.cause
}

func (k *Kernel) run(c *Context, stage string, fn func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			cause := panicCause(recovered)
			if cause == http.ErrAbortHandler {
				panic(cause)
			}

			failure := &panicFailure{stage: stage, cause: cause, stack: debug.Stack()}
			if c.response.Committed() {
				k.report(c, failure)
				panic(http.ErrAbortHandler)
			}

			err = failure
		}
	}()

	return fn()
}

func panicCause(recovered any) error {
	if cause, ok := recovered.(error); ok {
		return cause
	}

	return fmt.Errorf("%v", recovered)
}

func (k *Kernel) ignored(c *Context, err error) (ignored bool) {
	if k.Errors.Ignore == nil {
		return false
	}

	if failure := recoverPanic("error ignore panic", func() {
		ignored = k.Errors.Ignore(err)
	}); failure != nil {
		k.logHookFailure(c, "error ignore predicate failed", failure)
		return false
	}

	return ignored
}

func (k *Kernel) report(c *Context, err error) {
	if k.ignored(c, err) {
		return
	}

	logger := k.logger()
	if failure, ok := errors.AsType[*panicFailure](err); ok {
		logger.LogAttrs(c.Req.Context(), slog.LevelError, failure.stage,
			slog.String("method", c.Req.Method()),
			slog.String("path", c.Req.Path()),
			slog.Any("error", failure.cause),
			slog.String("stack", string(failure.stack)),
		)
	} else {
		logger.ErrorContext(c.Req.Context(), "request failed",
			"method", c.Req.Method(), "path", c.Req.Path(), "error", err)
	}

	k.callReport(c, err)
}

// reportToHook sends an error to Errors.Report without emitting another
// framework diagnostic. Callers use it at failure boundaries that already
// logged their own diagnostic, such as an error renderer or response writer
// failing after the original error was handled.
func (k *Kernel) reportToHook(c *Context, err error) {
	if k.ignored(c, err) {
		return
	}

	k.callReport(c, err)
}

func (k *Kernel) logBoundaryFailure(c *Context, message, secondaryKey string, err, secondary error) {
	args := []any{
		"method", c.Req.Method(),
		"path", c.Req.Path(),
		"error", err,
		secondaryKey, secondary,
	}
	if failure, ok := errors.AsType[*panicFailure](secondary); ok {
		args = append(args, "stack", string(failure.stack))
	} else if failure, ok := errors.AsType[*panicFailure](err); ok {
		args = append(args, "stack", string(failure.stack))
	}

	k.logger().ErrorContext(c.Req.Context(), message, args...)
}

func (k *Kernel) callReport(c *Context, err error) {
	if k.Errors.Report == nil {
		return
	}

	if failure := recoverPanic("error report panic", func() {
		k.Errors.Report(c.Req.Context(), err)
	}); failure != nil {
		k.logHookFailure(c, "error report failed", failure)
	}
}

func recoverPanic(stage string, fn func()) (failure *panicFailure) {
	defer func() {
		if recovered := recover(); recovered != nil {
			failure = &panicFailure{stage: stage, cause: panicCause(recovered), stack: debug.Stack()}
		}
	}()
	fn()

	return nil
}

func (k *Kernel) logHookFailure(c *Context, message string, failure *panicFailure) {
	k.logger().ErrorContext(c.Req.Context(), message,
		"method", c.Req.Method(),
		"path", c.Req.Path(),
		"error", failure.cause,
		"stage", failure.stage,
		"stack", string(failure.stack))
}
