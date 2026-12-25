package middleware_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

func TestLogger(t *testing.T) {
	conflict := errors.New("conflict")
	customLogger := func(out *bytes.Buffer) middleware.LoggerConfig {
		return middleware.LoggerConfig{Logger: slog.New(slog.NewJSONHandler(out, nil))}
	}

	tests := []struct {
		name             string
		configure        func(out *bytes.Buffer) middleware.LoggerConfig
		useDefaultLogger bool
		middlewares      func(cfg middleware.LoggerConfig) []rest.Middleware
		handler          func(c *rest.Context, calls *int) error
		route            string
		target           string
		incomingID       string
		wantCalls        int
		wantLogged       bool
		wantStatus       int
		wantBody         string
		wantMethod       string
		wantPath         string
		wantLoggedStatus int
		wantRoute        string
		wantRequestID    string
	}{
		{
			name:             "default logger records access",
			configure:        func(*bytes.Buffer) middleware.LoggerConfig { return middleware.LoggerConfig{} },
			useDefaultLogger: true,
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return c.Text("created").Status(http.StatusCreated)
			},
			route:            "/users/{id}",
			target:           "/users/42",
			wantCalls:        1,
			wantLogged:       true,
			wantStatus:       http.StatusCreated,
			wantBody:         "created",
			wantMethod:       http.MethodGet,
			wantPath:         "/users/42",
			wantLoggedStatus: http.StatusCreated,
			wantRoute:        "/users/{id}",
		},
		{
			name:      "custom logger records access",
			configure: customLogger,
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return c.Text("ok").Status(http.StatusAccepted)
			},
			route:            "/users/{id}",
			target:           "/users/7",
			wantCalls:        1,
			wantLogged:       true,
			wantStatus:       http.StatusAccepted,
			wantBody:         "ok",
			wantMethod:       http.MethodGet,
			wantPath:         "/users/7",
			wantLoggedStatus: http.StatusAccepted,
			wantRoute:        "/users/{id}",
		},
		{
			name:      "static route equal to path omits route attribute",
			configure: customLogger,
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return c.Text("ok")
			},
			route:            "/health",
			target:           "/health",
			wantCalls:        1,
			wantLogged:       true,
			wantStatus:       http.StatusOK,
			wantBody:         "ok",
			wantMethod:       http.MethodGet,
			wantPath:         "/health",
			wantLoggedStatus: http.StatusOK,
		},
		{
			name:      "includes request id set by request id middleware",
			configure: customLogger,
			middlewares: func(cfg middleware.LoggerConfig) []rest.Middleware {
				return []rest.Middleware{middleware.RequestID(), middleware.Logger(cfg)}
			},
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return c.Text("ok")
			},
			route:            "/users/{id}",
			target:           "/users/7",
			incomingID:       "request-7",
			wantCalls:        1,
			wantLogged:       true,
			wantStatus:       http.StatusOK,
			wantBody:         "ok",
			wantMethod:       http.MethodGet,
			wantPath:         "/users/7",
			wantLoggedStatus: http.StatusOK,
			wantRoute:        "/users/{id}",
			wantRequestID:    "request-7",
		},
		{
			name: "skip predicate suppresses record",
			configure: func(out *bytes.Buffer) middleware.LoggerConfig {
				cfg := customLogger(out)
				cfg.Skip = func(c *rest.Context) bool { return c.Req.Path() == "/health" }
				return cfg
			},
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return c.Text("ok")
			},
			route:      "/health",
			target:     "/health",
			wantCalls:  1,
			wantLogged: false,
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
		{
			name: "skip predicate returning false records access",
			configure: func(out *bytes.Buffer) middleware.LoggerConfig {
				cfg := customLogger(out)
				cfg.Skip = func(c *rest.Context) bool { return c.Req.Path() == "/health" }
				return cfg
			},
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return c.Text("ok")
			},
			route:            "/users/{id}",
			target:           "/users/7",
			wantCalls:        1,
			wantLogged:       true,
			wantStatus:       http.StatusOK,
			wantBody:         "ok",
			wantMethod:       http.MethodGet,
			wantPath:         "/users/7",
			wantLoggedStatus: http.StatusOK,
			wantRoute:        "/users/{id}",
		},
		{
			name:      "logs logical status produced by inner error policy",
			configure: customLogger,
			middlewares: func(cfg middleware.LoggerConfig) []rest.Middleware {
				return []rest.Middleware{
					middleware.Logger(cfg),
					middleware.Errors(func(e *rest.Errors) { e.Map(conflict, http.StatusConflict) }),
				}
			},
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return conflict
			},
			route:            "/",
			target:           "/",
			wantCalls:        1,
			wantLogged:       true,
			wantStatus:       http.StatusConflict,
			wantBody:         `{"message":"Conflict"}`,
			wantMethod:       http.MethodGet,
			wantPath:         "/",
			wantLoggedStatus: http.StatusConflict,
		},
		{
			name:      "logs and passes through unhandled handler error",
			configure: customLogger,
			handler: func(c *rest.Context, calls *int) error {
				*calls++
				return conflict
			},
			route:            "/",
			target:           "/",
			wantCalls:        1,
			wantLogged:       true,
			wantStatus:       http.StatusInternalServerError,
			wantBody:         `{"message":"Internal Server Error"}`,
			wantMethod:       http.MethodGet,
			wantPath:         "/",
			wantLoggedStatus: http.StatusOK,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&out, nil))
			if test.useDefaultLogger {
				previous := slog.Default()
				slog.SetDefault(logger)
				t.Cleanup(func() { slog.SetDefault(previous) })
			}

			cfg := test.configure(&out)
			if test.useDefaultLogger {
				cfg.Logger = nil
			}

			var mws []rest.Middleware
			if test.middlewares != nil {
				mws = test.middlewares(cfg)
			} else {
				mws = []rest.Middleware{middleware.Logger(cfg)}
			}

			engine := rest.New(rest.Options{Middleware: mws})
			calls := 0
			engine.Get(test.route, func(c *rest.Context) error {
				return test.handler(c, &calls)
			})

			req := httptest.NewRequest(http.MethodGet, test.target, nil)
			if test.incomingID != "" {
				req.Header.Set(middleware.RequestIDHeader, test.incomingID)
			}
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantCalls, calls)

			if !test.wantLogged {
				assert.Empty(t, out.String())
				return
			}

			lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
			require.Len(t, lines, 1)
			var record map[string]any
			require.NoError(t, json.Unmarshal(lines[0], &record))

			assert.Equal(t, "INFO", record["level"])
			assert.Equal(t, "request completed", record["msg"])
			assert.Equal(t, test.wantMethod, record["method"])
			assert.Equal(t, test.wantPath, record["path"])
			assert.Equal(t, float64(test.wantLoggedStatus), record["status"])

			duration, ok := record["duration_ms"].(float64)
			require.True(t, ok, "duration_ms = %v", record["duration_ms"])
			assert.GreaterOrEqual(t, duration, float64(0))

			if test.wantRequestID != "" {
				assert.Equal(t, test.wantRequestID, record["request_id"])
			} else {
				assert.NotContains(t, record, "request_id")
			}
			if test.wantRoute != "" {
				assert.Equal(t, test.wantRoute, record["route"])
			} else {
				assert.NotContains(t, record, "route")
			}
		})
	}
}

func TestLoggerDoesNotRecordPanickingHandler(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&out, nil))
	engine := rest.New(rest.Options{Middleware: []rest.Middleware{
		middleware.Logger(middleware.LoggerConfig{Logger: logger}),
	}})
	engine.Get("/", func(*rest.Context) error { panic("boom") })

	resp := httptest.NewRecorder()
	assert.PanicsWithValue(t, "boom", func() {
		engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))
	})
	assert.Empty(t, out.String())
}

func TestLoggerOptions(t *testing.T) {
	tests := []struct {
		name      string
		options   func(*slog.Logger) []middleware.LoggerConfig
		wantPanic string
	}{
		{
			name:    "no arguments uses default logger",
			options: func(*slog.Logger) []middleware.LoggerConfig { return nil },
		},
		{
			name: "one argument uses configured logger",
			options: func(logger *slog.Logger) []middleware.LoggerConfig {
				return []middleware.LoggerConfig{{Logger: logger}}
			},
		},
		{
			name: "multiple arguments panic",
			options: func(logger *slog.Logger) []middleware.LoggerConfig {
				return []middleware.LoggerConfig{{Logger: logger}, {}}
			},
			wantPanic: "middleware: Logger accepts at most one LoggerConfig",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&out, nil))
			previous := slog.Default()
			slog.SetDefault(logger)
			t.Cleanup(func() { slog.SetDefault(previous) })

			if test.wantPanic != "" {
				assert.PanicsWithValue(t, test.wantPanic, func() {
					middleware.Logger(test.options(logger)...)
				})
				return
			}

			engine := rest.New(rest.Options{Middleware: []rest.Middleware{
				middleware.Logger(test.options(logger)...),
			}})
			engine.Get("/", func(c *rest.Context) error { return c.Text("ok") })
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))

			assert.Equal(t, http.StatusOK, resp.Code)
			assert.Contains(t, out.String(), `"msg":"request completed"`)
		})
	}
}
