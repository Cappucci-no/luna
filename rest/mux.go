package rest

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/Cappucci-no/luna/rest/engine"
)

// Mux is the REST application core: it collects routes, composes middleware, and
// runs the request pipeline around each Endpoint. The Engine owns listening and
// routing. Routes register through the embedded Router; the route set freezes at
// the first Handle or Engine call.
type Mux struct {
	*Router

	middleware   Chain
	deps         *deps
	errorHandler ErrorHandler

	// builder builds the Engine on first use; nil reports ErrNoEngine.
	builder func() (Engine, error)
	once    sync.Once
	engine  Engine
	err     error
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

	m := &Mux{deps: newDeps(config, opts), builder: opts.Engine}
	m.Router = &Router{table: &table{mux: m}}
	if opts.Middleware != nil {
		opts.Middleware(&m.middleware)
	}
	m.SetErrorHandler(opts.ErrorHandler)

	return m
}

// SetBusiness stores the application-owned value every request reaches through
// Context.Business. The framework never interprets it, so an application builds
// its services once and hands them over here instead of threading a global. Set it
// before the Mux is served; the value is shared by all requests.
func (m *Mux) SetBusiness(business any) {
	m.deps.business = business
}

// SetErrorHandler replaces error handling. Nil restores the default. Configure it
// before serving.
func (m *Mux) SetErrorHandler(handler ErrorHandler) {
	if handler == nil {
		handler = DefaultErrorHandler
	}

	m.errorHandler = handler
}

// Engine builds and returns the Engine serving this Mux. The first call builds
// the engine from Options.Engine, registers every route on it, and stores the
// result; later calls return the same engine, so serving and draining share one
// instance. A failed initialization is retained as an error and never published.
func (m *Mux) Engine() (Engine, error) {
	m.once.Do(func() {
		if m.builder == nil {
			m.err = ErrNoEngine
			return
		}

		target, err := m.builder()
		if err != nil {
			m.err = err
			return
		}
		if target == nil {
			m.err = ErrNoEngine
			return
		}

		if err := m.attach(target); err != nil {
			m.err = errors.Join(err, target.Close())
			return
		}

		m.engine = target
	})

	return m.engine, m.err
}

// HTTPHandler exposes the route set as a standard http.Handler for a caller that
// owns its own net/http server. The serving Engine must implement
// engine.HTTPServer; one that does not reports ErrNotSupported. The returned
// handler serves the same routes as Engine.Serve, so a caller uses one path or the
// other, never both.
func (m *Mux) HTTPHandler() (http.Handler, error) {
	target, err := m.Engine()
	if err != nil {
		return nil, err
	}

	server, ok := target.(engine.HTTPServer)
	if !ok {
		return nil, unsupported("http.Handler serving")
	}

	return server.Handler(), nil
}

// attach registers routes on target. A registration panic releases target and
// leaves a sticky initialization error for later Engine calls while preserving
// the original panic for this caller.
func (m *Mux) attach(target Engine) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			m.err = errors.Join(
				fmt.Errorf("rest: engine initialization failed: %v", recovered),
				target.Close(),
			)
			panic(recovered)
		}
	}()

	return m.Handle(target)
}

// Handle freezes the route set and registers every collected route on target.
// Configuration is validated before the route set is sealed or any route is
// registered. The REST core composes each route's middleware once and hands the
// Engine a ready Endpoint.
func (m *Mux) Handle(target Engine) error {
	if target == nil {
		return ErrNoEngine
	}

	limit := m.deps.settings.maxBodyBytes
	if limit < 0 {
		return ErrInvalidBodyLimit
	}

	if limiter, ok := target.(BodyLimiter); ok {
		if err := limiter.SetMaxBodyBytes(limit); err != nil {
			return err
		}
	} else if limit > 0 {
		return unsupported("request body limit")
	}

	m.table.sealed = true
	for _, route := range m.table.routes {
		chain := slices.Concat(m.middleware, route.chain)
		handler := route.handler.Through(chain...)
		target.Handle(route.pattern, m.endpoint(route.pattern.Path, handler))
	}

	return nil
}

// endpoint adapts a composed Handler into the Endpoint an Engine dispatches. The
// Engine has already matched the route and captured params on r. The endpoint owns
// the request's Context and records the access log line once the reply is final.
func (m *Mux) endpoint(pattern string, handler Handler) Endpoint {
	return func(w ResponseWriter, r RequestReader) {
		c := acquire(r, w, m.deps)
		c.route = pattern
		defer c.release()

		start := time.Now()
		defer m.record(c, start)

		m.serve(c, handler)
	}
}

// record writes the access log line for a finished request. It runs after the
// reply is final and also while a request aborts, so status is whatever the engine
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
func (m *Mux) serve(c *Context, handler Handler) {
	handled := false

	err := m.run(c, "handler panic", func() error {
		return handler(c)
	})
	if err != nil {
		m.handleError(c, err)
		handled = true
	}

	if c.Committed() {
		return
	}

	err = m.run(c, "response panic", func() error {
		return c.Response.write(c)
	})
	if err == nil {
		return
	}

	if c.Committed() {
		logError(c, "response write failed", err)
		panic(engine.ErrAbort)
	}

	if !handled {
		m.handleError(c, err)
	}
	if !c.Committed() {
		m.writeError(c)
	}
}

// writeError sends the final error reply. The configured ErrorHandler has
// already run; a failure here falls back to a bare 500 exactly once. If even
// that cannot be sent before commitment, the connection is aborted.
func (m *Mux) writeError(c *Context) {
	err := m.writeResponse(c, "error response panic")
	if err == nil {
		return
	}
	if c.Committed() {
		logError(c, "error response write failed", err)
		panic(engine.ErrAbort)
	}

	c.Response.reset()
	DefaultErrorHandler(c, err)

	if err := m.writeResponse(c, "bare error response panic"); err != nil {
		logError(c, "bare error response write failed", err)
		panic(engine.ErrAbort)
	}
}

// writeResponse writes the current declaration behind the recovery boundary.
func (m *Mux) writeResponse(c *Context, stage string) error {
	return m.run(c, stage, func() error {
		return c.Response.write(c)
	})
}

// handleError resets the pending reply and lets the configured ErrorHandler
// build a new one. A panic inside the error handler itself is recovered into a
// bare 500 while the error reply is still uncommitted; committing before a panic
// aborts the connection through run.
func (m *Mux) handleError(c *Context, err error) {
	if c.Committed() {
		logError(c, "response already committed", err)
		return
	}

	c.Response.reset()

	if panicErr := m.run(c, "error handler panic", func() error {
		m.errorHandler(c, err)
		return nil
	}); panicErr != nil {
		c.Response.reset()
		DefaultErrorHandler(c, panicErr)
	}

	if !c.Response.declared() && !c.Committed() {
		c.Status(http.StatusInternalServerError).NoContent()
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

// run invokes fn, converting a panic into a framework error. Abort signals are
// forwarded unchanged. A panic after commitment aborts the connection through
// engine.ErrAbort, allowing the engine to stop or close the native connection.
func (m *Mux) run(c *Context, stage string, fn func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			cause := panicCause(recovered)
			if cause == http.ErrAbortHandler || errors.Is(cause, engine.ErrAbort) {
				panic(cause)
			}

			logRecovered(c, stage, cause)

			if c.Committed() {
				panic(engine.ErrAbort)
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
func acquire(r RequestReader, w ResponseWriter, deps *deps) *Context {
	c := contexts.Get().(*Context)
	c.Req = Request{reader: r, deps: deps}
	c.Response.writer = w
	c.Response.head = r.Method() == http.MethodHead
	c.Response.ctx = c
	c.deps = deps

	return c
}

// release clears the Context and returns it to the pool.
func (c *Context) release() {
	*c = Context{}
	contexts.Put(c)
}

// The HTTP contracts live in rest/engine, which imports nothing from this
// package. These aliases keep them reachable through the core and document the
// single dependency direction: implementations depend on core + engine, the core
// depends on engine, and engine depends on neither.
type (
	Engine         = engine.Engine
	Endpoint       = engine.Endpoint
	Pattern        = engine.Pattern
	RequestReader  = engine.RequestReader
	ResponseWriter = engine.ResponseWriter
	Form           = engine.Form
	FormParser     = engine.FormParser
	BodyLimiter    = engine.BodyLimiter
	Flusher        = engine.Flusher
)
