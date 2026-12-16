package rest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

// Mux is the REST application core: it collects routes, composes middleware, and
// runs the request pipeline around each handler on net/http. Routes register
// through the embedded Router; the route set freezes at the first request. Mux
// implements http.Handler, so an application hands it to an http.Server.
type Mux struct {
	*Router

	middleware          Chain
	deps                *deps
	errorHandler        ErrorHandler
	defaultErrorHandler ErrorHandler

	router  *http.ServeMux
	prepare func() error

	once       sync.Once
	prepareErr error
}

// contexts recycles Context values between requests.
var contexts = sync.Pool{New: func() any { return new(Context) }}

// New builds a Mux from an optional Options without performing I/O. New accepts
// at most one Options; configuration callbacks are not merged, so a second
// Options is a programming error and panics.
func New(options ...Options) *Mux {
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
	if err := config.validate(); err != nil {
		panic(err)
	}

	m := &Mux{
		deps:                newDeps(config, opts),
		router:              http.NewServeMux(),
		defaultErrorHandler: newErrors(opts.Errors).Handle,
	}
	m.Router = &Router{table: &table{mux: m}}
	if opts.Middleware != nil {
		opts.Middleware(&m.middleware)
	}
	if opts.Routes != nil {
		opts.Routes(m.Router)
	}
	m.SetErrorHandler(nil)

	return m
}

// SetBusiness stores the application-owned value every request reaches through
// Context.Business. The framework never interprets it, so an application builds
// its services once and hands them over here instead of threading a global. Set it
// before the Mux is served; the value is shared by all requests.
func (m *Mux) SetBusiness(business any) {
	m.deps.business = business
}

// SetErrorHandler replaces error handling, bypassing Options.Errors until nil
// restores the handler assembled from those mappings and DefaultErrorHandler.
// Configure it before serving.
func (m *Mux) SetErrorHandler(handler ErrorHandler) {
	if handler == nil {
		handler = m.defaultErrorHandler
	}

	m.errorHandler = handler
}

// ServeHTTP runs one request through the registered routes. The route set is
// mounted on the first request, so registration and configuration failures happen
// before anything is served. A hook installed with SetPrepare runs at the same
// point, once, and its failure answers every request instead of serving a half
// built application.
func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.once.Do(m.start)

	if m.prepareErr != nil {
		slog.Error("rest: application not started", "error", m.prepareErr)
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)

		return
	}

	m.router.ServeHTTP(w, r)
}

// SetPrepare installs the hook that runs once, before the first request routes.
// The application layer uses it to build what every handler depends on, so a host
// that serves the Mux directly sees the same startup as one that calls Run.
func (m *Mux) SetPrepare(prepare func() error) { m.prepare = prepare }

// start runs the startup hook and mounts the routes, in that order.
func (m *Mux) start() {
	if m.prepare != nil {
		m.prepareErr = m.prepare()
	}
	if m.prepareErr != nil {
		return
	}

	m.register()
}

// register freezes the route set and mounts every route on the ServeMux. Each
// route's middleware is composed exactly once, so a request only runs the chain.
func (m *Mux) register() {
	m.table.sealed = true

	for _, route := range m.table.routes {
		chain := slices.Concat(m.middleware, route.chain)
		handler := route.handler.Through(chain...)
		m.router.Handle(route.pattern.String(), m.endpoint(route.pattern.Path, handler, route))
	}
}

// endpoint adapts a composed Handler into the http.Handler ServeMux dispatches.
// ServeMux has already matched the route and captured params on r. The endpoint
// applies the limits and deadlines of the route, owns the request's Context, and
// records the access log line once the reply is final.
//
// The route's limits are resolved once, at registration, so a request only compares
// them.
func (m *Mux) endpoint(pattern string, handler Handler, route *Route) http.Handler {
	limits := m.deps.settings.limits.merge(route.limits)
	timeout := m.deps.settings.timeout
	if route.timeout != nil {
		timeout = *route.timeout
	}
	bodyTimeout := m.deps.settings.bodyTimeout

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limit := limits.Body; limit > 0 && r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}

		if timeout > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()

			r = r.WithContext(ctx)
		}

		c := acquire(r, w, m.deps, limits, bodyTimeout)
		c.route = pattern
		defer c.release()

		start := time.Now()
		defer m.record(c, start)

		m.serve(c, handler)
	})
}

// record writes the access log line for a finished request. It runs after the
// reply is final and also while a request aborts, so status is whatever the client
// received or 500 when nothing was declared.
func (m *Mux) record(c *Context, start time.Time) {
	if !m.deps.settings.records(c.Req.Path()) {
		return
	}

	status := c.StatusCode()
	if status == 0 {
		status = http.StatusInternalServerError
	}

	level := slog.LevelInfo
	switch {
	case status >= http.StatusInternalServerError:
		level = slog.LevelError
	case status >= http.StatusBadRequest:
		level = slog.LevelWarn
	}

	attrs := []slog.Attr{
		slog.String("method", c.Req.Method()),
		slog.String("path", c.Req.Path()),
		slog.Int("status", status),
		slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
	}
	if route := c.Route(); route != "" && route != c.Req.Path() {
		attrs = append(attrs, slog.String("route", route))
	}
	if size := c.Size(); size > 0 {
		attrs = append(attrs, slog.Int64("size", size))
	}

	slog.LogAttrs(c.Req.Context(), level, "request completed", attrs...)
}

// serve runs the handler and writes its reply behind one recovery boundary.
// Errors from the handler, a reply producer, a finalizer or a writer enter the
// same pipeline. Once the original error enters fail, the error handler runs
// at most once, even when its own reply cannot be written.
func (m *Mux) serve(c *Context, handler Handler) {
	err := m.run(c, "handler panic", func() error {
		return handler(c)
	})
	if err != nil {
		m.fail(c, err)
		return
	}

	if c.Committed() {
		return
	}

	err = m.writeResponse(c, "response panic")
	if err == nil {
		return
	}

	if c.Committed() {
		logError(c, "response write failed", err)
		panic(http.ErrAbortHandler)
	}

	m.fail(c, err)
}

// writeResponse writes the current declaration behind the recovery boundary.
func (m *Mux) writeResponse(c *Context, stage string) error {
	return m.run(c, stage, func() error {
		return c.Response.write(c)
	})
}

// fail is the single error pipeline for one request. It discards the uncommitted
// reply, invokes the configured ErrorHandler once and commits its reply. Handler
// errors, an undeclared reply, a panic or a failed write of that reply all fall
// back to a fixed 500 without invoking the ErrorHandler again. If the error reply
// was already committed, the connection aborts instead of sending a second reply.
func (m *Mux) fail(c *Context, err error) {
	if c.Committed() {
		logError(c, "response already committed", err)
		return
	}

	c.Response.reset()

	handlerErr := m.run(c, "error handler panic", func() error {
		return m.errorHandler(c, err)
	})
	if handlerErr == nil && !c.Response.declared() && !c.Committed() {
		handlerErr = errNoErrorReply
	}

	if handlerErr != nil {
		logHandlerFailure(c, err, handlerErr)
		if c.Committed() {
			panic(http.ErrAbortHandler)
		}

		m.fallback(c)
		return
	}

	if c.Response.StatusCode() >= http.StatusInternalServerError {
		logError(c, "request failed", err)
	}
	if c.Committed() {
		return
	}

	writeErr := m.writeResponse(c, "error response panic")
	if writeErr == nil {
		return
	}
	if c.Committed() {
		logHandlerFailure(c, err, writeErr)
		panic(http.ErrAbortHandler)
	}

	logHandlerFailure(c, err, writeErr)
	m.fallback(c)
}

// fallback commits the framework-owned 500 reply. It bypasses the configured
// handler, error renderers and response callbacks; a failed write leaves no
// second reply to attempt, so the connection aborts.
func (m *Mux) fallback(c *Context) {
	c.Response.resetFallback()
	c.Response.pending = reply{
		status:      http.StatusInternalServerError,
		contentType: "application/json",
		body:        []byte(`{"message":"Internal Server Error"}`),
	}

	if err := m.writeResponse(c, "fallback response panic"); err != nil {
		logError(c, "fallback response write failed", err)
		panic(http.ErrAbortHandler)
	}
}

// logRecovered records a recovered panic and its stack.
func logRecovered(c *Context, stage string, cause error) {
	slog.ErrorContext(c.Req.Context(), stage,
		"method", c.Req.Method(),
		"path", c.Req.Path(),
		"error", cause,
		"stack", string(debug.Stack()))
}

// run invokes fn, converting a panic into a framework error. A panic after
// commitment aborts the connection through http.ErrAbortHandler, which net/http
// already treats as "stop this connection without another reply".
func (m *Mux) run(c *Context, stage string, fn func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			cause := panicCause(recovered)
			if cause == http.ErrAbortHandler {
				panic(cause)
			}

			logRecovered(c, stage, cause)

			if c.Committed() {
				panic(http.ErrAbortHandler)
			}

			err = panicError(cause)
		}
	}()

	return fn()
}

// panicCause converts a recovered value into an error.
func panicCause(recovered any) error {
	if cause, ok := recovered.(error); ok {
		return cause
	}

	return fmt.Errorf("%v", recovered)
}

// panicError wraps a recovered panic as an internal server error. The recovery
// boundary already recorded the cause and stack, so the wrapper carries that fact
// and the reply path does not record it again.
func panicError(cause error) error {
	return reportedError{&httpError{code: http.StatusInternalServerError, cause: fmt.Errorf("rest: panic: %w", cause)}}
}

// acquire takes a Context from the pool for one request.
func acquire(r *http.Request, w http.ResponseWriter, deps *deps, limits Limits, bodyTimeout time.Duration) *Context {
	c := contexts.Get().(*Context)
	c.Req = Request{
		raw:         r,
		deps:        deps,
		limits:      limits,
		bodyTimeout: bodyTimeout,
		controller:  http.NewResponseController(w),
	}
	c.Response.writer = w
	c.Response.head = r.Method == http.MethodHead
	c.Response.ctx = c
	c.deps = deps

	return c
}

// release removes multipart temporary files, clears the Context, and returns it to
// the pool. The endpoint's request owns the parsed form, so the cleanup lives with
// the Context that request created rather than with the request the server passed
// in.
func (c *Context) release() {
	if raw := c.Req.raw; raw != nil && raw.MultipartForm != nil {
		_ = raw.MultipartForm.RemoveAll()
		raw.MultipartForm = nil
	}

	c.Req.clearReadDeadline()

	*c = Context{}
	contexts.Put(c)
}

// ErrInvalidBodyLimit reports a body limit below NoLimit. New panics with it,
// because limits are fixed before serving starts.
var ErrInvalidBodyLimit = errors.New("rest: invalid request body limit")
