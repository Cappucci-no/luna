package rest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEngineDefaults(t *testing.T) {
	tests := []struct {
		name string
		new  func() *rest.Engine
	}{
		{"no options", func() *rest.Engine { return rest.New() }},
		{"zero options", func() *rest.Engine { return rest.New(rest.Options{}) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := test.new()
			require.NotNil(t, engine)
			require.NotNil(t, engine.Router)

			engine.Get("/none", func(c *rest.Context) error { return c.NoContent() })
			engine.Get("/empty", func(*rest.Context) error { return nil })
			engine.Get("/ip", func(c *rest.Context) error { return c.Text(c.Req.ClientIP()) })

			resp := serve(engine, http.MethodGet, "/none", "", "")
			assert.Equal(t, http.StatusNoContent, resp.Code)
			assert.Empty(t, resp.Body.String())

			req := httptest.NewRequest(http.MethodGet, "/ip", nil)
			req.RemoteAddr = "198.51.100.8:4321"
			req.Header.Set("X-Forwarded-For", "203.0.113.9")
			resp = pass(t, engine, req)
			assert.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, "198.51.100.8", resp.Body.String())
			assert.Equal(t, "text/plain; charset=utf-8", resp.Header().Get("Content-Type"))

			resp = serve(engine, http.MethodGet, "/missing", "", "")
			assert.Equal(t, http.StatusNotFound, resp.Code)
			assert.Equal(t, `{"message":"Not Found"}`, resp.Body.String())
			assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))

			resp = serve(engine, http.MethodGet, "/empty", "", "")
			assert.Equal(t, http.StatusOK, resp.Code)
			assert.Empty(t, resp.Body.String())
		})
	}
}

func TestEngineAssemblesProxyOptions(t *testing.T) {
	tests := []struct {
		name      string
		options   rest.Options
		remote    string
		forwarded string
		want      string
	}{
		{
			name:      "untrusted by default",
			options:   rest.Options{},
			remote:    "198.51.100.8:4321",
			forwarded: "203.0.113.9",
			want:      "198.51.100.8",
		},
		{
			name:      "wildcard trusts every peer",
			options:   rest.Options{Proxies: []string{"*"}},
			remote:    "198.51.100.8:4321",
			forwarded: "203.0.113.9",
			want:      "203.0.113.9",
		},
		{
			name:      "trusted CIDR",
			options:   rest.Options{Proxies: []string{"198.51.100.0/24"}},
			remote:    "198.51.100.8:4321",
			forwarded: "203.0.113.9",
			want:      "203.0.113.9",
		},
		{
			name:      "trusted address walks forwarding chain",
			options:   rest.Options{Proxies: []string{"198.51.100.8", "203.0.113.0/24"}},
			remote:    "198.51.100.8:4321",
			forwarded: "192.0.2.7, 203.0.113.9",
			want:      "192.0.2.7",
		},
		{
			name:      "trusted IPv6 address",
			options:   rest.Options{Proxies: []string{"2001:db8::1"}},
			remote:    "[2001:db8::1]:443",
			forwarded: "2001:db8::2",
			want:      "2001:db8::2",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := rest.New(test.options)
			engine.Get("/", func(c *rest.Context) error { return c.Text(c.Req.ClientIP()) })

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = test.remote
			if test.forwarded != "" {
				req.Header.Set("X-Forwarded-For", test.forwarded)
			}
			resp := pass(t, engine, req)
			require.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, test.want, resp.Body.String())
		})
	}
}

func TestEngineAssemblesMiddlewareOptions(t *testing.T) {
	var order []string
	trace := func(name string) rest.Middleware {
		return func(c *rest.Context, next rest.Handler) error {
			order = append(order, name+"-in")
			err := next(c)
			order = append(order, name+"-out")
			return err
		}
	}
	teapot := errors.New("teapot")
	configured := 0
	engine := rest.New(rest.Options{
		Middleware: []rest.Middleware{
			trace("global"),
			middleware.Errors(func(policy *rest.Errors) {
				configured++
				policy.Map(teapot, http.StatusTeapot)
			}),
		},
	})
	require.Equal(t, 1, configured)
	engine.Get("/error", func(*rest.Context) error { return teapot }).Middleware(trace("route"))

	resp := serve(engine, http.MethodGet, "/error", "", "")
	require.Equal(t, http.StatusTeapot, resp.Code)
	assert.Equal(t, []string{"global-in", "route-in", "route-out", "global-out"}, order)
}

func TestEngineMiddlewareOrder(t *testing.T) {
	tests := []struct {
		name       string
		globals    []string
		routes     []string
		stopAt     string
		wantOrder  []string
		wantStatus int
		wantBody   string
	}{
		{
			name:    "global and route middleware nest in declared order",
			globals: []string{"global-1", "global-2"},
			routes:  []string{"route-1", "route-2"},
			wantOrder: []string{
				"global-1-in", "global-2-in", "route-1-in", "route-2-in",
				"handler",
				"route-2-out", "route-1-out", "global-2-out", "global-1-out",
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "route middleware short circuits inner layers",
			globals:    []string{"global-1"},
			routes:     []string{"route-1", "stop", "route-3"},
			stopAt:     "stop",
			wantOrder:  []string{"global-1-in", "route-1-in", "stop-in", "stop-out", "route-1-out", "global-1-out"},
			wantStatus: http.StatusOK,
			wantBody:   "stopped",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var order []string
			trace := func(name string, stop bool) rest.Middleware {
				return func(c *rest.Context, next rest.Handler) error {
					order = append(order, name+"-in")
					if stop {
						order = append(order, name+"-out")
						return c.Text(test.wantBody)
					}
					err := next(c)
					order = append(order, name+"-out")
					return err
				}
			}

			var options rest.Options
			for _, name := range test.globals {
				options.Middleware = append(options.Middleware, trace(name, false))
			}
			engine := rest.New(options)
			routeChain := make([]rest.Middleware, 0, len(test.routes))
			for _, name := range test.routes {
				routeChain = append(routeChain, trace(name, test.stopAt == name))
			}
			engine.Get("/", func(c *rest.Context) error {
				order = append(order, "handler")
				return c.NoContent()
			}).Middleware(routeChain...)

			resp := serve(engine, http.MethodGet, "/", "", "")
			require.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantOrder, order)
		})
	}
}

func TestEngineSnapshotsOptionsSlices(t *testing.T) {
	original := func(c *rest.Context, next rest.Handler) error {
		c.Header().Set("X-Middleware", "configured")
		return next(c)
	}
	middlewares := []rest.Middleware{original}
	proxies := []string{"*"}
	engine := rest.New(rest.Options{
		Proxies:    proxies,
		Middleware: middlewares,
	})
	middlewares[0] = func(*rest.Context, rest.Handler) error {
		panic("mutated middleware called")
	}
	proxies[0] = "not-a-cidr"
	engine.Get("/", func(c *rest.Context) error { return c.Text(c.Req.ClientIP()) })

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "198.51.100.8:4321"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	resp := pass(t, engine, req)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "203.0.113.9", resp.Body.String())
	assert.Equal(t, "configured", resp.Header().Get("X-Middleware"))
}

func TestEngineRejectsInvalidConstructorArguments(t *testing.T) {
	tests := []struct {
		name      string
		construct func()
		want      string
	}{
		{
			name:      "more than one options",
			construct: func() { rest.New(rest.Options{}, rest.Options{}) },
			want:      "rest: New accepts at most one Options",
		},
		{
			name:      "nil middleware",
			construct: func() { rest.New(rest.Options{Middleware: []rest.Middleware{nil}}) },
			want:      "rest: global middleware invalid: middleware 0 is nil",
		},
		{
			name: "nil middleware after valid middleware",
			construct: func() {
				rest.New(rest.Options{Middleware: []rest.Middleware{
					func(*rest.Context, rest.Handler) error { return nil },
					nil,
				}})
			},
			want: "rest: global middleware invalid: middleware 1 is nil",
		},
		{
			name:      "invalid proxy address",
			construct: func() { rest.New(rest.Options{Proxies: []string{"not-an-ip"}}) },
			want:      `rest: invalid trusted proxy "not-an-ip"`,
		},
		{
			name:      "invalid proxy prefix",
			construct: func() { rest.New(rest.Options{Proxies: []string{"192.0.2.0/33"}}) },
			want:      `rest: invalid trusted proxy "192.0.2.0/33"`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				test.construct()
			}()
			require.NotNil(t, recovered)
			assert.Contains(t, fmt.Sprint(recovered), test.want)
		})
	}
}

func TestEngineFinalizesOnFirstRequest(t *testing.T) {
	const freezeMessage = "rest: routes must be registered before Router.Handler freezes the table"

	var calls atomic.Int32
	engine := newEngine(testOptions{Middleware: func(chain *[]rest.Middleware) {
		*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
			calls.Add(1)
			return next(c)
		})
	}})
	route := engine.Get("/", func(c *rest.Context) error {
		calls.Add(1)
		return c.NoContent()
	})
	route.Name("home")
	route.Middleware(func(c *rest.Context, next rest.Handler) error {
		calls.Add(1)
		return next(c)
	})

	resp := serve(engine, http.MethodGet, "/", "", "")
	require.Equal(t, http.StatusNoContent, resp.Code)
	assert.Equal(t, int32(3), calls.Load())

	tests := []struct {
		name   string
		mutate func()
	}{
		{"rename route", func() { route.Name("changed") }},
		{
			name: "append route middleware",
			mutate: func() {
				route.Middleware(func(c *rest.Context, next rest.Handler) error { return next(c) })
			},
		},
		{
			name: "register another route",
			mutate: func() {
				engine.Get("/later", func(c *rest.Context) error { return c.NoContent() })
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.PanicsWithValue(t, freezeMessage, test.mutate)
		})
	}

	resp = serve(engine, http.MethodGet, "/", "", "")
	require.Equal(t, http.StatusNoContent, resp.Code)
	assert.Equal(t, int32(6), calls.Load())
}

func TestEngineConcurrentRegistrationAndFirstRequest(t *testing.T) {
	const (
		workers       = 32
		freezeMessage = "rest: routes must be registered before Router.Handler freezes the table"
	)

	engine := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Get("/", func(c *rest.Context) error { return c.NoContent() })
	}})
	var (
		registered atomic.Int32
		frozen     atomic.Int32
	)
	start := make(chan struct{})
	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			<-start
			defer func() {
				if recovered := recover(); recovered != nil {
					message, ok := recovered.(string)
					if !ok || message != freezeMessage {
						errCh <- fmt.Errorf("unexpected registration panic: %v", recovered)
						return
					}
					frozen.Add(1)
				}
			}()
			engine.Get(fmt.Sprintf("/route-%d", i), func(c *rest.Context) error { return c.NoContent() })
			registered.Add(1)
		})
	}
	close(start)

	resp := serve(engine, http.MethodGet, "/", "", "")
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}
	require.Equal(t, http.StatusNoContent, resp.Code)
	assert.Equal(t, int32(workers), registered.Load()+frozen.Load())
	require.PanicsWithValue(t, freezeMessage, func() {
		engine.Get("/late", func(c *rest.Context) error { return c.NoContent() })
	})
}

func TestEngineCompilationFailureModes(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(engine *rest.Engine, handler rest.Handler, route rest.Middleware)
		want    string
	}{
		{
			name: "duplicate route name",
			prepare: func(engine *rest.Engine, handler rest.Handler, route rest.Middleware) {
				engine.Get("/one", handler).Middleware(route).Name("same")
				engine.Get("/two", handler).Name("same")
			},
			want: "duplicate route name",
		},
		{
			name: "missing route handler",
			prepare: func(engine *rest.Engine, _ rest.Handler, _ rest.Middleware) {
				engine.Get("/nil", nil)
			},
			want: "has no handler",
		},
		{
			name: "nil route middleware",
			prepare: func(engine *rest.Engine, handler rest.Handler, _ rest.Middleware) {
				engine.Get("/nil-middleware", handler).Middleware(nil)
			},
			want: "middleware 0 is nil",
		},
		{
			name: "conflicting route patterns",
			prepare: func(engine *rest.Engine, handler rest.Handler, _ rest.Middleware) {
				engine.Get("/users/{id}", handler)
				engine.Get("/users/{name}", handler)
			},
			want: "route compilation failed",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				globalCalls  atomic.Int32
				routeCalls   atomic.Int32
				handlerCalls atomic.Int32
			)
			engine := newEngine(testOptions{Middleware: func(chain *[]rest.Middleware) {
				*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
					globalCalls.Add(1)
					return next(c)
				})
			}})
			handler := func(c *rest.Context) error {
				handlerCalls.Add(1)
				return c.NoContent()
			}
			route := func(c *rest.Context, next rest.Handler) error {
				routeCalls.Add(1)
				return next(c)
			}
			test.prepare(engine, handler, route)

			_, err := engine.Router.Handler()
			require.Error(t, err)
			assert.ErrorContains(t, err, "rest: route compilation failed")
			assert.ErrorContains(t, err, test.want)

			for range 2 {
				resp := serve(engine, http.MethodGet, "/", "", "")
				assert.Equal(t, http.StatusServiceUnavailable, resp.Code)
				assert.Equal(t, "Service Unavailable\n", resp.Body.String())
				assert.Equal(t, "text/plain; charset=utf-8", resp.Header().Get("Content-Type"))
				assert.Equal(t, "nosniff", resp.Header().Get("X-Content-Type-Options"))
			}
			assert.Zero(t, globalCalls.Load())
			assert.Zero(t, routeCalls.Load())
			assert.Zero(t, handlerCalls.Load())
		})
	}
}

func TestEngineCompilationFailureIsSticky(t *testing.T) {
	var (
		globalCalls  atomic.Int32
		routeCalls   atomic.Int32
		handlerCalls atomic.Int32
	)
	engine := rest.New(rest.Options{Middleware: []rest.Middleware{
		func(c *rest.Context, next rest.Handler) error {
			globalCalls.Add(1)
			return next(c)
		},
	}})
	handler := func(c *rest.Context) error {
		handlerCalls.Add(1)
		return c.NoContent()
	}
	routeMiddleware := func(c *rest.Context, next rest.Handler) error {
		routeCalls.Add(1)
		return next(c)
	}
	engine.Get("/one", handler).Middleware(routeMiddleware).Name("same")
	second := engine.Get("/two", handler).Name("same")

	_, err := engine.Router.Handler()
	require.Error(t, err)
	assert.ErrorContains(t, err, "duplicate route name")

	for range 2 {
		resp := serve(engine, http.MethodGet, "/one", "", "")
		assert.Equal(t, http.StatusServiceUnavailable, resp.Code)
		assert.Equal(t, "Service Unavailable\n", resp.Body.String())
		assert.Equal(t, "text/plain; charset=utf-8", resp.Header().Get("Content-Type"))
		assert.Equal(t, "nosniff", resp.Header().Get("X-Content-Type-Options"))
	}

	second.Name("two")
	compiled, err := engine.Router.Handler()
	require.NoError(t, err)
	require.NotNil(t, compiled)

	resp := serve(engine, http.MethodGet, "/two", "", "")
	assert.Equal(t, http.StatusServiceUnavailable, resp.Code)
	assert.Equal(t, "Service Unavailable\n", resp.Body.String())
	assert.Zero(t, globalCalls.Load())
	assert.Zero(t, routeCalls.Load())
	assert.Zero(t, handlerCalls.Load())
}

func TestEngineGlobalErrorMiddleware(t *testing.T) {
	boom := errors.New("boom")
	var (
		statuses []int
		causes   []error
	)
	engine := rest.New(rest.Options{
		Middleware: []rest.Middleware{
			func(c *rest.Context, next rest.Handler) error {
				err := next(c)
				statuses = append(statuses, c.Resp.StatusCode())
				causes = append(causes, err)
				return err
			},
			middleware.Errors(func(policy *rest.Errors) {
				policy.Map(boom, http.StatusConflict)
			}),
		},
	})
	engine.Get("/error", func(*rest.Context) error { return boom })

	resp := serve(engine, http.MethodGet, "/error", "", "")
	require.Equal(t, http.StatusConflict, resp.Code)
	assert.Equal(t, `{"message":"Conflict"}`, resp.Body.String())
	assert.Equal(t, []int{http.StatusConflict}, statuses)
	assert.Equal(t, []error{nil}, causes)
}

func TestEngineErrorFlow(t *testing.T) {
	tests := []struct {
		name            string
		handle          rest.Handler
		wantBody        string
		wantCode        int
		wantContentType string
		wantPanic       any
	}{
		{
			name:            "unhandled error renders safe 500",
			handle:          func(*rest.Context) error { return errors.New("secret") },
			wantBody:        `{"message":"Internal Server Error"}`,
			wantCode:        http.StatusInternalServerError,
			wantContentType: "application/json",
		},
		{
			name:            "typed error preserves status",
			handle:          func(*rest.Context) error { return rest.Error{Status: http.StatusConflict, Err: errors.New("secret")} },
			wantBody:        `{"message":"Conflict"}`,
			wantCode:        http.StatusConflict,
			wantContentType: "application/json",
		},
		{
			name: "producer error falls back to 500",
			handle: func(c *rest.Context) error {
				return c.StreamFunc(func(*rest.Context) error { return errors.New("stream failed") })
			},
			wantBody:        `{"message":"Internal Server Error"}`,
			wantCode:        http.StatusInternalServerError,
			wantContentType: "application/json",
		},
		{
			name: "error after commit panics",
			handle: func(c *rest.Context) error {
				c.WriteHeader(http.StatusAccepted)
				_, _ = c.WriteString("partial")
				return errors.New("after commit")
			},
			wantBody:  "partial",
			wantCode:  http.StatusAccepted,
			wantPanic: http.ErrAbortHandler,
		},
		{
			name: "producer error after write panics",
			handle: func(c *rest.Context) error {
				return c.StreamFunc(func(c *rest.Context) error {
					_, _ = c.WriteString("partial")
					return errors.New("stream failed")
				})
			},
			wantBody:  "partial",
			wantCode:  http.StatusOK,
			wantPanic: http.ErrAbortHandler,
		},
		{
			name: "direct write success bypasses commit",
			handle: func(c *rest.Context) error {
				c.WriteHeader(http.StatusCreated)
				_, err := c.WriteString("written")
				return err
			},
			wantBody: "written",
			wantCode: http.StatusCreated,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", test.handle)
			}})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			rec := httptest.NewRecorder()
			if test.wantPanic != nil {
				require.PanicsWithValue(t, test.wantPanic, func() { engine.ServeHTTP(rec, req) })
			} else {
				require.NotPanics(t, func() { engine.ServeHTTP(rec, req) })
			}
			assert.Equal(t, test.wantCode, rec.Code)
			assert.Equal(t, test.wantBody, rec.Body.String())
			if test.wantContentType != "" {
				assert.Equal(t, test.wantContentType, rec.Header().Get("Content-Type"))
			}
		})
	}
}

func TestEngineFallbackWriteFailurePanics(t *testing.T) {
	engine := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Get("/", func(c *rest.Context) error {
			return c.StreamFunc(func(*rest.Context) error { return errors.New("stream failed") })
		})
	}})
	writer := &failingResponseWriter{header: make(http.Header)}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	require.PanicsWithValue(t, http.ErrAbortHandler, func() { engine.ServeHTTP(writer, req) })
	assert.Equal(t, http.StatusInternalServerError, writer.status)
}

type failingResponseWriter struct {
	header http.Header
	status int
}

func (w *failingResponseWriter) Header() http.Header {
	return w.header
}

func (w *failingResponseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *failingResponseWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestEngineRequestPoolReusesContexts(t *testing.T) {
	var (
		seen       []*rest.Context
		wantHeader string
	)
	engine := newEngine(testOptions{Middleware: func(chain *[]rest.Middleware) {
		*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
			if c.Get("leak") != nil {
				return errors.New("context value leaked between requests")
			}
			if c.Route() != "" {
				return errors.New("route leaked between requests")
			}
			if len(c.Header()) != 0 {
				return errors.New("response header leaked between requests")
			}
			seen = append(seen, c)
			c.Set("leak", "set")
			c.Header().Set("X-Request", wantHeader)
			return next(c)
		})
	}})
	engine.Get("/", func(c *rest.Context) error {
		if c.Get("leak") != "set" {
			return errors.New("middleware value missing")
		}
		return c.Text(c.Req.Query("id"))
	})

	const requests = 8
	for i := range requests {
		wantHeader = fmt.Sprintf("request-%d", i)
		id := fmt.Sprintf("%d", i)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/?id="+id, nil)
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, id, rec.Body.String())
		assert.Equal(t, wantHeader, rec.Header().Get("X-Request"))
	}
	require.Len(t, seen, requests)

	reused := false
	for i := 1; i < len(seen); i++ {
		if seen[i] == seen[i-1] {
			reused = true
			break
		}
	}
	require.True(t, reused, "sequential requests did not reuse a pooled Context")
}

func TestEnginePreservesWriterHeaders(t *testing.T) {
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	tests := []struct {
		name       string
		options    rest.Options
		handle     rest.Handler
		wantStatus int
	}{
		{
			name:       "successful reply",
			handle:     func(c *rest.Context) error { return c.Text("ok").Header("X-Inner", "set") },
			wantStatus: http.StatusOK,
		},
		{
			name: "replaced reply",
			handle: func(c *rest.Context) error {
				c.JSON(map[string]string{"replaced": "reply"})
				return c.Text("ok")
			},
			wantStatus: http.StatusOK,
		},
		{
			name:       "unhandled error",
			handle:     func(*rest.Context) error { return errors.New("boom") },
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "recovered panic",
			options: rest.Options{Middleware: []rest.Middleware{
				middleware.Recovery(middleware.RecoveryConfig{Logger: discard}),
			}},
			handle:     func(*rest.Context) error { panic("boom") },
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := rest.New(test.options)
			engine.Get("/", test.handle)
			rec := httptest.NewRecorder()
			rec.Header().Set("X-Outer", "preserved")
			rec.Header().Set("Content-Type", "application/vnd.outer+json")

			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

			assert.Equal(t, test.wantStatus, rec.Code)
			assert.Equal(t, "preserved", rec.Header().Get("X-Outer"))
			assert.Equal(t, "application/vnd.outer+json", rec.Header().Get("Content-Type"))
		})
	}
}

func TestEngineConcurrentRequests(t *testing.T) {
	const workers = 32

	release := make(chan struct{})
	contexts := make(chan *rest.Context, workers)
	var entered atomic.Int32
	engine := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Get("/users/{id}", func(c *rest.Context) error {
			id := c.Req.Param("id")
			c.Set("id", id)
			contexts <- c
			if entered.Add(1) == workers {
				close(release)
			}
			select {
			case <-release:
			case <-time.After(5 * time.Second):
				return errors.New("concurrent handlers did not overlap")
			}
			got, _ := c.Get("id").(string)
			return c.JSON(map[string]string{
				"id":    id,
				"got":   got,
				"query": c.Req.Query("q"),
			})
		})
	}})

	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Go(func() {
			id := fmt.Sprintf("%d", i)
			req := httptest.NewRequest(http.MethodGet, "/users/"+id+"?q="+id, nil)
			resp := pass(t, engine, req)
			if resp.Code != http.StatusOK {
				errCh <- fmt.Errorf("request %s: status = %d, body = %s", id, resp.Code, resp.Body.String())
				return
			}
			want := fmt.Sprintf(`{"got":%q,"id":%q,"query":%q}`, id, id, id)
			if resp.Body.String() != want {
				errCh <- fmt.Errorf("request %s: body = %s, want %s", id, resp.Body.String(), want)
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err)
	}

	close(contexts)
	unique := make(map[*rest.Context]struct{}, workers)
	for c := range contexts {
		unique[c] = struct{}{}
	}
	assert.Len(t, unique, workers)
}

func TestEngineReleasesRequestResources(t *testing.T) {
	t.Run("cancels derived contexts after response production", func(t *testing.T) {
		var first, second context.Context
		engine := newEngine(testOptions{Routes: func(r *rest.Router) {
			r.Get("/", func(c *rest.Context) error {
				c.Timeout(time.Minute)
				first = c.Req.Context()
				c.Timeout(time.Minute)
				second = c.Req.Context()
				return c.StreamFunc(func(c *rest.Context) error {
					if first.Err() != nil || second.Err() != nil {
						return errors.New("context canceled before production")
					}
					_, err := c.WriteString("streamed")
					return err
				})
			})
		}})

		resp := serve(engine, http.MethodGet, "/", "", "")
		require.Equal(t, http.StatusOK, resp.Code)
		require.Equal(t, "streamed", resp.Body.String())
		require.ErrorIs(t, first.Err(), context.Canceled)
		require.ErrorIs(t, second.Err(), context.Canceled)
	})

	t.Run("removes multipart temporary files", func(t *testing.T) {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("file", "luna.txt")
		require.NoError(t, err)
		_, err = part.Write([]byte("0123456789abcdef"))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		req := httptest.NewRequest(http.MethodPost, "/", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		var header *multipart.FileHeader
		engine := newEngine(testOptions{Routes: func(r *rest.Router) {
			r.Post("/", func(c *rest.Context) error {
				if _, err := c.Req.FormValue("name", rest.FormOptions{MaxMemory: 1}); err != nil {
					return err
				}
				if req.MultipartForm == nil || len(req.MultipartForm.File["file"]) != 1 {
					return errors.New("multipart form was not retained")
				}
				header = req.MultipartForm.File["file"][0]
				file, err := header.Open()
				if err != nil {
					return err
				}
				_, err = io.Copy(io.Discard, file)
				if closeErr := file.Close(); err == nil {
					err = closeErr
				}
				return err
			})
		}})

		resp := pass(t, engine, req)
		require.Equal(t, http.StatusOK, resp.Code)
		require.Nil(t, req.MultipartForm)
		require.NotNil(t, header)
		_, openErr := header.Open()
		require.Error(t, openErr)
	})
}

func lunaText(configure func(*rest.Options)) http.Handler {
	var options rest.Options
	if configure != nil {
		configure(&options)
	}
	app := rest.New(options)
	app.Get("/static", func(c *rest.Context) error { return c.Text("Hello, World!") })

	return app
}

func muxText(configure func(http.Handler) http.Handler) http.Handler {
	mux := http.NewServeMux()
	var handler http.Handler = mux
	mux.HandleFunc("GET /static", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Hello, World!")
	})
	if configure != nil {
		handler = configure(handler)
	}

	return handler
}

func lunaParamText(configure func(*rest.Options)) http.Handler {
	var options rest.Options
	if configure != nil {
		configure(&options)
	}
	app := rest.New(options)
	app.Get("/users/{id}", func(c *rest.Context) error { return c.Text("user " + c.Req.Param("id")) })

	return app
}

func muxParamText(configure func(http.Handler) http.Handler) http.Handler {
	mux := http.NewServeMux()
	var handler http.Handler = mux
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "user "+r.PathValue("id"))
	})
	if configure != nil {
		handler = configure(handler)
	}

	return handler
}

func lunaParamJSON(configure func(*rest.Options)) http.Handler {
	var options rest.Options
	if configure != nil {
		configure(&options)
	}
	app := rest.New(options)
	app.Get("/json/{id}", func(c *rest.Context) error {
		return c.JSON(map[string]string{"id": c.Req.Param("id"), "name": "luna"})
	})

	return app
}

func muxParamJSON(configure func(http.Handler) http.Handler) http.Handler {
	mux := http.NewServeMux()
	var handler http.Handler = mux
	mux.HandleFunc("GET /json/{id}", func(w http.ResponseWriter, r *http.Request) {
		body, err := json.Marshal(map[string]string{"id": r.PathValue("id"), "name": "luna"})
		if err != nil {
			panic(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	if configure != nil {
		handler = configure(handler)
	}

	return handler
}

func withLunaMiddleware(options *rest.Options) {
	options.Middleware = append(options.Middleware, func(c *rest.Context, next rest.Handler) error {
		c.Header().Set("X-Request-ID", "test")
		start := time.Now()
		err := next(c)
		_ = time.Since(start)

		return err
	})
}

func withMuxMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "test")
		start := time.Now()
		next.ServeHTTP(w, r)
		_ = time.Since(start)
	})
}

func benchmarkHandler(b *testing.B, handler http.Handler, method, target string) {
	b.Helper()
	request := httptest.NewRequest(method, target, nil)
	writer := &benchResponseWriter{header: make(http.Header)}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		clear(writer.header)
		writer.status = 0
		handler.ServeHTTP(writer, request)
	}
}

type benchResponseWriter struct {
	header http.Header
	status int
}

func (w *benchResponseWriter) Header() http.Header {
	return w.header
}

func (w *benchResponseWriter) WriteHeader(status int) {
	w.status = status
}

func (w *benchResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}

	return len(p), nil
}

func benchmarkRequest(method, target string) *http.Request {
	return httptest.NewRequest(method, target, nil)
}

func BenchmarkEngineStaticText(b *testing.B) {
	benchmarkHandler(b, lunaText(nil), http.MethodGet, "/static")
}

func BenchmarkStdlibStaticText(b *testing.B) {
	benchmarkHandler(b, muxText(nil), http.MethodGet, "/static")
}

func BenchmarkEngineParamText(b *testing.B) {
	benchmarkHandler(b, lunaParamText(nil), http.MethodGet, "/users/42")
}

func BenchmarkStdlibParamText(b *testing.B) {
	benchmarkHandler(b, muxParamText(nil), http.MethodGet, "/users/42")
}

func BenchmarkEngineParamJSON(b *testing.B) {
	benchmarkHandler(b, lunaParamJSON(nil), http.MethodGet, "/json/42")
}

func BenchmarkStdlibParamJSON(b *testing.B) {
	benchmarkHandler(b, muxParamJSON(nil), http.MethodGet, "/json/42")
}

func BenchmarkEngineMiddlewareText(b *testing.B) {
	benchmarkHandler(b, lunaText(withLunaMiddleware), http.MethodGet, "/static")
}

func BenchmarkStdlibMiddlewareText(b *testing.B) {
	benchmarkHandler(b, muxText(withMuxMiddleware), http.MethodGet, "/static")
}

func benchmarkHTTP(b *testing.B, handler http.Handler, target string) {
	b.Helper()
	server := httptest.NewServer(handler)
	defer server.Close()

	transport := &http.Transport{
		MaxIdleConns:        256,
		MaxIdleConnsPerHost: 256,
		DisableCompression:  true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	warmup, err := client.Get(server.URL + target)
	if err != nil {
		b.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, warmup.Body)
	_ = warmup.Body.Close()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			request, err := http.NewRequest(http.MethodGet, server.URL+target, nil)
			if err != nil {
				b.Error(err)
				return
			}
			response, err := client.Do(request)
			if err != nil {
				b.Error(err)
				return
			}
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
		}
	})
}

func BenchmarkHTTPEngineStaticText(b *testing.B) {
	benchmarkHTTP(b, lunaText(nil), "/static")
}

func BenchmarkHTTPStdlibStaticText(b *testing.B) {
	benchmarkHTTP(b, muxText(nil), "/static")
}

func BenchmarkHTTPEngineParamText(b *testing.B) {
	benchmarkHTTP(b, lunaParamText(nil), "/users/42")
}

func BenchmarkHTTPStdlibParamText(b *testing.B) {
	benchmarkHTTP(b, muxParamText(nil), "/users/42")
}

func BenchmarkHTTPEngineParamJSON(b *testing.B) {
	benchmarkHTTP(b, lunaParamJSON(nil), "/json/42")
}

func BenchmarkHTTPStdlibParamJSON(b *testing.B) {
	benchmarkHTTP(b, muxParamJSON(nil), "/json/42")
}

func BenchmarkHTTPEngineMiddlewareText(b *testing.B) {
	benchmarkHTTP(b, lunaText(withLunaMiddleware), "/static")
}

func BenchmarkHTTPStdlibMiddlewareText(b *testing.B) {
	benchmarkHTTP(b, muxText(withMuxMiddleware), "/static")
}

type testOptions struct {
	Routes     func(*rest.Router)
	Middleware func(*[]rest.Middleware)
	Errors     func(*rest.Errors)
	Proxies    []string
}

func newEngine(options ...testOptions) *rest.Engine {
	opts := testOptions{}
	if len(options) != 0 {
		opts = options[0]
	}

	var global []rest.Middleware
	if opts.Middleware != nil {
		opts.Middleware(&global)
	}
	if opts.Errors != nil {
		global = append(global, middleware.Errors(opts.Errors))
	}
	engine := rest.New(rest.Options{
		Proxies:    opts.Proxies,
		Middleware: global,
	})
	if opts.Routes != nil {
		opts.Routes(engine.Router)
	}

	return engine
}

func serve(handler http.Handler, method, target, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp := httptest.NewRecorder()
	handler.ServeHTTP(resp, req)

	return resp
}

func pass(t *testing.T, engine *rest.Engine, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, request)

	return resp
}

func quietLogs(t *testing.T) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

func requirePanic(t *testing.T, fn func()) {
	t.Helper()
	require.Panics(t, fn)
}
