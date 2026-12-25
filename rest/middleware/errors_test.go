package middleware_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

func TestErrors(t *testing.T) {
	conflict := errors.New("conflict")
	unavailable := errors.New("unavailable")
	secret := errors.New("secret detail")

	tests := []struct {
		name            string
		configure       func(t *testing.T, e *rest.Errors)
		handler         rest.Handler
		wantStatus      int
		wantBody        string
		wantContentType string
	}{
		{
			name:            "passes through successful handler",
			configure:       func(*testing.T, *rest.Errors) {},
			handler:         func(c *rest.Context) error { return c.Text("ok").Status(http.StatusCreated) },
			wantStatus:      http.StatusCreated,
			wantBody:        "ok",
			wantContentType: "text/plain; charset=utf-8",
		},
		{
			name: "maps configured error",
			configure: func(_ *testing.T, e *rest.Errors) {
				e.Map(conflict, http.StatusConflict)
			},
			handler:         func(*rest.Context) error { return conflict },
			wantStatus:      http.StatusConflict,
			wantBody:        `{"message":"Conflict"}`,
			wantContentType: "application/json",
		},
		{
			name: "maps wrapped error",
			configure: func(_ *testing.T, e *rest.Errors) {
				e.Map(conflict, http.StatusConflict)
			},
			handler:         func(*rest.Context) error { return fmt.Errorf("wrapped: %w", conflict) },
			wantStatus:      http.StatusConflict,
			wantBody:        `{"message":"Conflict"}`,
			wantContentType: "application/json",
		},
		{
			name: "first matching rule wins",
			configure: func(_ *testing.T, e *rest.Errors) {
				e.Map(conflict, http.StatusConflict)
				e.Map(unavailable, http.StatusUnprocessableEntity)
			},
			handler:         func(*rest.Context) error { return errors.Join(conflict, unavailable) },
			wantStatus:      http.StatusConflict,
			wantBody:        `{"message":"Conflict"}`,
			wantContentType: "application/json",
		},
		{
			name: "mapping order determines the first match",
			configure: func(_ *testing.T, e *rest.Errors) {
				e.Map(unavailable, http.StatusUnprocessableEntity)
				e.Map(conflict, http.StatusConflict)
			},
			handler:         func(*rest.Context) error { return errors.Join(conflict, unavailable) },
			wantStatus:      http.StatusUnprocessableEntity,
			wantBody:        `{"message":"Unprocessable Entity"}`,
			wantContentType: "application/json",
		},
		{
			name:            "resolves status from rest.Error",
			configure:       func(*testing.T, *rest.Errors) {},
			handler:         func(*rest.Context) error { return rest.Error{Status: http.StatusTeapot} },
			wantStatus:      http.StatusTeapot,
			wantBody:        `{"message":"I'm a teapot"}`,
			wantContentType: "application/json",
		},
		{
			name:            "resolves deadline exceeded to service unavailable",
			configure:       func(*testing.T, *rest.Errors) {},
			handler:         func(*rest.Context) error { return fmt.Errorf("deadline: %w", context.DeadlineExceeded) },
			wantStatus:      http.StatusServiceUnavailable,
			wantBody:        `{"message":"Service Unavailable"}`,
			wantContentType: "application/json",
		},
		{
			name: "mapping overrides resolved status",
			configure: func(_ *testing.T, e *rest.Errors) {
				e.Map(context.DeadlineExceeded, http.StatusGatewayTimeout)
			},
			handler:         func(*rest.Context) error { return context.DeadlineExceeded },
			wantStatus:      http.StatusGatewayTimeout,
			wantBody:        `{"message":"Gateway Timeout"}`,
			wantContentType: "application/json",
		},
		{
			name:            "hides unmapped error detail",
			configure:       func(*testing.T, *rest.Errors) {},
			handler:         func(*rest.Context) error { return secret },
			wantStatus:      http.StatusInternalServerError,
			wantBody:        `{"message":"Internal Server Error"}`,
			wantContentType: "application/json",
		},
		{
			name: "custom renderer receives mapped error and status",
			configure: func(t *testing.T, e *rest.Errors) {
				e.Map(conflict, http.StatusConflict)
				e.Handler(func(c *rest.Context, err error) error {
					assert.ErrorIs(t, err, conflict)
					assert.Equal(t, http.StatusConflict, c.Resp.StatusCode())
					return c.JSON(map[string]string{"error": "conflict"})
				})
			},
			handler:         func(*rest.Context) error { return conflict },
			wantStatus:      http.StatusConflict,
			wantBody:        `{"error":"conflict"}`,
			wantContentType: "application/json",
		},
		{
			name: "custom renderer replaces default for unmapped error",
			configure: func(t *testing.T, e *rest.Errors) {
				e.Handler(func(c *rest.Context, err error) error {
					assert.ErrorIs(t, err, secret)
					assert.Equal(t, http.StatusInternalServerError, c.Resp.StatusCode())
					return c.Text("handled").Status(http.StatusInternalServerError)
				})
			},
			handler:         func(*rest.Context) error { return secret },
			wantStatus:      http.StatusInternalServerError,
			wantBody:        "handled",
			wantContentType: "text/plain; charset=utf-8",
		},
		{
			name: "renderer failure falls back to engine default",
			configure: func(_ *testing.T, e *rest.Errors) {
				e.Map(conflict, http.StatusConflict)
				e.Handler(func(*rest.Context, error) error { return errors.New("render failed") })
			},
			handler:         func(*rest.Context) error { return conflict },
			wantStatus:      http.StatusInternalServerError,
			wantBody:        `{"message":"Internal Server Error"}`,
			wantContentType: "application/json",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := rest.New(rest.Options{Middleware: []rest.Middleware{
				middleware.Errors(func(e *rest.Errors) { test.configure(t, e) }),
			}})
			engine.Get("/", test.handler)

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			if test.wantContentType != "" {
				assert.Equal(t, test.wantContentType, resp.Header().Get("Content-Type"))
			}
		})
	}
}

func TestErrorsPanics(t *testing.T) {
	conflict := errors.New("conflict")

	tests := []struct {
		name       string
		configure  func(*rest.Errors)
		handler    rest.Handler
		wantPanic  any
		wantStatus int
	}{
		{
			name:       "handler panic propagates",
			configure:  func(*rest.Errors) {},
			handler:    func(*rest.Context) error { panic("boom") },
			wantPanic:  "boom",
			wantStatus: http.StatusOK,
		},
		{
			name: "renderer panic propagates",
			configure: func(e *rest.Errors) {
				e.Handler(func(*rest.Context, error) error { panic("renderer failed") })
			},
			handler:    func(*rest.Context) error { return conflict },
			wantPanic:  "renderer failed",
			wantStatus: http.StatusOK,
		},
		{
			name: "error after committed response aborts",
			configure: func(e *rest.Errors) {
				e.Map(conflict, http.StatusConflict)
			},
			handler: func(c *rest.Context) error {
				c.WriteHeader(http.StatusAccepted)
				return conflict
			},
			wantPanic:  http.ErrAbortHandler,
			wantStatus: http.StatusAccepted,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := rest.New(rest.Options{Middleware: []rest.Middleware{middleware.Errors(test.configure)}})
			engine.Get("/", test.handler)

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			resp := httptest.NewRecorder()
			assert.PanicsWithValue(t, test.wantPanic, func() {
				engine.ServeHTTP(resp, req)
			})
			assert.Equal(t, test.wantStatus, resp.Code)
		})
	}
}

func TestErrorsConfigure(t *testing.T) {
	t.Run("configure runs once at construction", func(t *testing.T) {
		conflict := errors.New("conflict")
		calls := 0
		policy := middleware.Errors(func(e *rest.Errors) {
			calls++
			e.Map(conflict, http.StatusConflict)
		})
		assert.Equal(t, 1, calls)

		engine := rest.New(rest.Options{Middleware: []rest.Middleware{policy}})
		engine.Get("/", func(*rest.Context) error { return conflict })
		for range 3 {
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))
			require.Equal(t, http.StatusConflict, resp.Code)
		}
		assert.Equal(t, 1, calls)
	})

	t.Run("policies remain independent", func(t *testing.T) {
		first := errors.New("first")
		second := errors.New("second")
		both := errors.Join(first, second)

		engineA := rest.New(rest.Options{Middleware: []rest.Middleware{
			middleware.Errors(func(e *rest.Errors) { e.Map(first, http.StatusConflict) }),
		}})
		engineA.Get("/", func(*rest.Context) error { return both })

		engineB := rest.New(rest.Options{Middleware: []rest.Middleware{
			middleware.Errors(func(e *rest.Errors) { e.Map(second, http.StatusUnprocessableEntity) }),
		}})
		engineB.Get("/", func(*rest.Context) error { return both })

		respA := httptest.NewRecorder()
		engineA.ServeHTTP(respA, httptest.NewRequest(http.MethodGet, "/", nil))
		respB := httptest.NewRecorder()
		engineB.ServeHTTP(respB, httptest.NewRequest(http.MethodGet, "/", nil))

		assert.Equal(t, http.StatusConflict, respA.Code)
		assert.Equal(t, http.StatusUnprocessableEntity, respB.Code)
	})

	t.Run("nil configure panics", func(t *testing.T) {
		var configure func(*rest.Errors)
		assert.Panics(t, func() {
			_ = middleware.Errors(configure)
		})
	})

	tests := []struct {
		name      string
		configure func(*rest.Errors)
		wantPanic string
	}{
		{
			name:      "nil mapping target",
			configure: func(e *rest.Errors) { e.Map(nil, http.StatusBadRequest) },
			wantPanic: "rest: error mapping target is nil",
		},
		{
			name:      "non-error mapping status",
			configure: func(e *rest.Errors) { e.Map(errors.New("x"), http.StatusOK) },
			wantPanic: "rest: error mapping requires a standard 4xx or 5xx status",
		},
		{
			name:      "unknown mapping status",
			configure: func(e *rest.Errors) { e.Map(errors.New("x"), 599) },
			wantPanic: "rest: error mapping requires a standard 4xx or 5xx status",
		},
		{
			name:      "nil renderer",
			configure: func(e *rest.Errors) { e.Handler(nil) },
			wantPanic: "rest: error renderer is nil",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, test.wantPanic, func() {
				_ = middleware.Errors(test.configure)
			})
		})
	}
}
