package rest

import (
	"fmt"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
)

// Mux is the REST application core: it collects routes, composes middleware, and
// runs the request pipeline around each Endpoint. The Engine owns listening and
// routing. Routes register through the embedded Router; the route set freezes at
// the first Handle or Engine call.
type Mux struct {
	*Router

	middleware   Chain
	services     *Services
	errorHandler ErrorHandler

	// builder builds the Engine on first use; nil reports ErrNoEngine.
	builder func() (Engine, error)
	once    sync.Once
	engine  Engine
	err     error
}

// contexts recycles Context values between requests.
var contexts = sync.Pool{New: func() any { return new(Context) }}

// New builds a Mux from options without performing I/O.
func New(opts Options) *Mux {
	config := DefaultConfig()
	if opts.Config != nil {
		opts.Config(&config)
	}

	m := &Mux{services: newServices(config, opts), builder: opts.Engine}
	m.Router = &Router{table: &table{mux: m}}
	if opts.Middleware != nil {
		opts.Middleware(&m.middleware)
	}
	m.SetErrorHandler(opts.ErrorHandler)

	return m
}

// SetErrorHandler replaces error handling. Nil restores the default.
func (m *Mux) SetErrorHandler(handler ErrorHandler) {
	if handler == nil {
		handler = DefaultErrorHandler
	}

	m.errorHandler = handler
}

// Engine builds and returns the Engine serving this Mux. The first call builds
// the engine from Options.Engine, registers every route on it, and stores the
// result; later calls return the same engine, so serving and draining share one
// instance. Without an engine builder it reports ErrNoEngine: the application
// layer owns the default choice.
func (m *Mux) Engine() (Engine, error) {
	m.once.Do(func() {
		if m.builder == nil {
			m.err = ErrNoEngine
			return
		}

		engine, err := m.builder()
		if err != nil {
			m.err = err
			return
		}

		m.Handle(engine)
		m.engine = engine
	})

	return m.engine, m.err
}

// Handle freezes the route set and registers every collected route on target.
// The REST core composes each route's middleware once, here, and hands the Engine
// a ready Endpoint. Engines that accept the configured body limit receive it
// before any route is registered.
func (m *Mux) Handle(target Engine) {
	m.table.sealed = true
	if limiter, ok := target.(BodyLimiter); ok {
		limiter.SetMaxBodyBytes(m.services.settings.maxBodyBytes)
	}

	for _, route := range m.table.routes {
		handler := route.handler.Through(slices.Concat(m.middleware, route.chain)...)
		target.Handle(route.pattern, m.endpoint(handler))
	}
}

// endpoint adapts a composed Handler into the Endpoint an Engine dispatches. The
// Engine has already matched the route and captured params on r. Handler and
// response panics are recovered, logged with their stack, and rendered as 500
// while the response is still uncommitted; http.ErrAbortHandler is forwarded.
func (m *Mux) endpoint(handler Handler) Endpoint {
	return func(w ResponseWriter, r RequestReader) {
		c := acquire(r, w, m.services)
		defer c.release()
		m.serve(c, handler)
	}
}

// serve runs the handler and writes its reply behind one recovery boundary.
// The stage variable names whichever panic is recovered; error replies and
// writes after a panic use the guarded helpers below.
func (m *Mux) serve(c *Context, handler Handler) {
	stage := "handler panic"
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}

		cause := panicCause(recovered)
		if cause == http.ErrAbortHandler {
			panic(cause)
		}

		logRecovered(c, stage, cause)
		m.recoverResponse(c, panicError(cause))
	}()

	if err := handler(c); err != nil {
		m.handleError(c, err)
	}

	stage = "response panic"
	c.Response.finalize()
	if c.Committed() {
		return
	}

	if err := c.Response.write(c); err != nil {
		m.handleError(c, err)
		if c.Committed() {
			return
		}

		if err := m.write(c); err != nil {
			logError(c, "failed to write response", err)
		}
	}
}

// recoverResponse writes an error reply after a recovered panic.
func (m *Mux) recoverResponse(c *Context, err error) {
	m.handleError(c, err)
	if c.Committed() {
		return
	}

	if writeErr := m.write(c); writeErr != nil {
		logError(c, "failed to write response", writeErr)
	}
}

// write finalizes and sends the pending reply, recovering a panic from a
// deferred producer.
func (m *Mux) write(c *Context) error {
	return m.run(c, "response panic", func() error {
		c.Response.finalize()
		if c.Committed() {
			return nil
		}

		return c.Response.write(c)
	})
}

// logRecovered records a recovered panic and its stack.
func logRecovered(c *Context, stage string, cause error) {
	c.services.logger.ErrorContext(c.Req.Context(), stage,
		"method", c.Req.Method(),
		"path", c.Req.Path(),
		"error", cause,
		"stack", string(debug.Stack()))
}

// run invokes fn, converting a panic into an internal server error. The panic
// value and stack are logged; http.ErrAbortHandler is re-panicked so the server
// aborts the connection as net/http expects.
func (m *Mux) run(c *Context, stage string, fn func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			cause := panicCause(recovered)
			if cause == http.ErrAbortHandler {
				panic(cause)
			}

			logRecovered(c, stage, cause)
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

// panicError wraps a recovered panic as an internal server error.
func panicError(cause error) error {
	return &httpError{code: http.StatusInternalServerError, cause: fmt.Errorf("rest: panic: %w", cause)}
}

// handleError resets the pending reply and lets the error handler build a new one.
// A panic inside the error handler itself is recovered into a bare 500.
func (m *Mux) handleError(c *Context, err error) {
	c.Response.reset()

	if panicErr := m.run(c, "error handler panic", func() error {
		m.errorHandler(c, err)
		return nil
	}); panicErr != nil {
		c.Response.reset()
		DefaultErrorHandler(c, panicErr)
	}

	if !c.Response.declared() {
		c.Status(http.StatusInternalServerError).NoContent()
	}
}

// acquire takes a Context from the pool for one request.
func acquire(r RequestReader, w ResponseWriter, services *Services) *Context {
	c := contexts.Get().(*Context)
	c.Req = Request{reader: r, services: services}
	c.Response.writer = w
	c.services = services

	return c
}

// release clears the Context and returns it to the pool.
func (c *Context) release() {
	*c = Context{}
	contexts.Put(c)
}
