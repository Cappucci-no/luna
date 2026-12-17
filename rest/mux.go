package rest

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

type Mux struct {
	*Router

	config Config
	router *http.ServeMux

	renderer   Renderer
	files      fs.FS
	ipResolver IPResolver
	business   any

	middleware   Chain
	errorHandler ErrorHandler

	skipPaths map[string]struct{}

	once       sync.Once
	prepare    func() error
	prepareErr error
}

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

	skipPaths := make(map[string]struct{}, len(config.AccessLog.SkipPaths))
	for _, path := range config.AccessLog.SkipPaths {
		skipPaths[path] = struct{}{}
	}
	config.AccessLog.SkipPaths = nil

	m := &Mux{
		config:       config,
		router:       http.NewServeMux(),
		renderer:     opts.Renderer,
		files:        opts.Files,
		ipResolver:   opts.IPResolver,
		errorHandler: newErrors(opts.Errors).Handle,
		skipPaths:    skipPaths,
	}
	m.Router = &Router{table: new(table)}
	if opts.Middleware != nil {
		opts.Middleware(&m.middleware)
	}
	if opts.Routes != nil {
		opts.Routes(m.Router)
	}

	return m
}

func (m *Mux) SetBusiness(business any) {
	m.business = business
}

func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.once.Do(m.start)

	if m.prepareErr != nil {
		slog.Error("rest: application not started", "error", m.prepareErr)
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)

		return
	}

	m.router.ServeHTTP(w, r)
}

func (m *Mux) SetPrepare(prepare func() error) { m.prepare = prepare }

func (m *Mux) start() {
	if m.prepare != nil {
		m.prepareErr = m.prepare()
	}
	if m.prepareErr != nil {
		return
	}

	m.register()
}

func (m *Mux) register() {
	m.table.sealed = true

	for _, route := range m.table.routes {
		chain := slices.Concat(m.middleware, route.chain)
		handler := route.handler.Through(chain...)
		m.router.Handle(route.pattern.String(), m.endpoint(route.pattern.Path, handler, route))
	}
}

func (m *Mux) endpoint(pattern string, handler Handler, route *Route) http.Handler {
	limits := m.config.Limits.merge(route.limits)
	timeout := m.config.Timeout
	if route.timeout != nil {
		timeout = *route.timeout
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limit := limits.Body; limit > 0 && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}

		if timeout > 0 {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()

			r = r.WithContext(ctx)
		}

		c := m.acquire(r, w, limits)
		c.route = pattern
		defer c.release()

		start := time.Now()
		defer m.record(c, start)

		m.serve(c, handler)
	})
}

func (m *Mux) record(c *Context, start time.Time) {
	path := c.Req.Path()
	if !m.config.AccessLog.Enabled {
		return
	}
	if _, skip := m.skipPaths[path]; skip {
		return
	}

	status := c.StatusCode()
	if !c.Committed() {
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
		slog.String("path", path),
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

func (m *Mux) writeResponse(c *Context, stage string) error {
	return m.run(c, stage, func() error {
		return c.Response.write(c)
	})
}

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

func logRecovered(c *Context, stage string, cause error) {
	slog.ErrorContext(c.Req.Context(), stage,
		"method", c.Req.Method(),
		"path", c.Req.Path(),
		"error", cause,
		"stack", string(debug.Stack()))
}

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

func panicCause(recovered any) error {
	if cause, ok := recovered.(error); ok {
		return cause
	}

	return fmt.Errorf("%v", recovered)
}

func panicError(cause error) error {
	return reportedError{&httpError{code: http.StatusInternalServerError, err: fmt.Errorf("rest: panic: %w", cause)}}
}

var ErrInvalidBodyLimit = errors.New("rest: invalid request body limit")
