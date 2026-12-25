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

func TestRecovery(t *testing.T) {
	conflict := errors.New("conflict")
	const serverErrorBody = `{"message":"Internal Server Error"}`

	tests := []struct {
		name                string
		useDefaultLogger    bool
		middlewares         func(cfg middleware.RecoveryConfig) []rest.Middleware
		handler             rest.Handler
		wantStatus          int
		wantBody            string
		wantPanicLog        bool
		wantPanicValue      string
		wantCompletedStatus int
	}{
		{
			name:           "recovers panic into default response",
			handler:        func(*rest.Context) error { panic("boom") },
			wantStatus:     http.StatusInternalServerError,
			wantBody:       serverErrorBody,
			wantPanicLog:   true,
			wantPanicValue: "boom",
		},
		{
			name:           "recovers non-string panic value",
			handler:        func(*rest.Context) error { panic(errors.New("kaboom")) },
			wantStatus:     http.StatusInternalServerError,
			wantBody:       serverErrorBody,
			wantPanicLog:   true,
			wantPanicValue: "kaboom",
		},
		{
			name: "recovers panic raised while rendering an error",
			middlewares: func(cfg middleware.RecoveryConfig) []rest.Middleware {
				return []rest.Middleware{
					middleware.Recovery(cfg),
					middleware.Errors(func(e *rest.Errors) {
						e.Handler(func(*rest.Context, error) error { panic("renderer failed") })
					}),
				}
			},
			handler:        func(*rest.Context) error { return conflict },
			wantStatus:     http.StatusInternalServerError,
			wantBody:       serverErrorBody,
			wantPanicLog:   true,
			wantPanicValue: "renderer failed",
		},
		{
			name:             "uses default logger when logger is nil",
			useDefaultLogger: true,
			handler:          func(*rest.Context) error { panic("boom") },
			wantStatus:       http.StatusInternalServerError,
			wantBody:         serverErrorBody,
			wantPanicLog:     true,
			wantPanicValue:   "boom",
		},
		{
			name: "logger outside recovery records completed status",
			middlewares: func(cfg middleware.RecoveryConfig) []rest.Middleware {
				return []rest.Middleware{
					middleware.Logger(middleware.LoggerConfig{Logger: cfg.Logger}),
					middleware.Recovery(cfg),
				}
			},
			handler:             func(*rest.Context) error { panic("boom") },
			wantStatus:          http.StatusInternalServerError,
			wantBody:            serverErrorBody,
			wantPanicLog:        true,
			wantPanicValue:      "boom",
			wantCompletedStatus: http.StatusInternalServerError,
		},
		{
			name:       "passes through successful response",
			handler:    func(c *rest.Context) error { return c.Text("created").Status(http.StatusCreated) },
			wantStatus: http.StatusCreated,
			wantBody:   "created",
		},
		{
			name:       "passes through error to engine",
			handler:    func(*rest.Context) error { return rest.Error{Status: http.StatusTeapot} },
			wantStatus: http.StatusTeapot,
			wantBody:   `{"message":"I'm a teapot"}`,
		},
		{
			name: "passes business error to inner error policy",
			middlewares: func(cfg middleware.RecoveryConfig) []rest.Middleware {
				return []rest.Middleware{
					middleware.Recovery(cfg),
					middleware.Errors(func(e *rest.Errors) {
						e.Map(conflict, http.StatusConflict)
						e.Handler(func(c *rest.Context, _ error) error {
							return c.JSON(map[string]string{"error": "conflict"})
						})
					}),
				}
			},
			handler:    func(*rest.Context) error { return conflict },
			wantStatus: http.StatusConflict,
			wantBody:   `{"error":"conflict"}`,
		},
		{
			name:         "recovers panic with nil value",
			handler:      func(*rest.Context) error { panic(nil) },
			wantStatus:   http.StatusInternalServerError,
			wantBody:     serverErrorBody,
			wantPanicLog: true,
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
				logger = nil
			}

			cfg := middleware.RecoveryConfig{Logger: logger}
			var mws []rest.Middleware
			if test.middlewares != nil {
				mws = test.middlewares(cfg)
			} else {
				mws = []rest.Middleware{middleware.Recovery(cfg)}
			}

			engine := rest.New(rest.Options{Middleware: mws})
			engine.Get("/", test.handler)

			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())

			records := recoveryDecodeRecords(t, out.Bytes())
			panicRecord := recoveryFindRecord(records, "request panic")
			completedRecord := recoveryFindRecord(records, "request completed")

			if test.wantPanicLog {
				require.NotNil(t, panicRecord, "records = %v", records)
				assert.Equal(t, "ERROR", panicRecord["level"])
				if test.wantPanicValue != "" {
					assert.Equal(t, test.wantPanicValue, panicRecord["panic"])
				}
				stack, ok := panicRecord["stack"].(string)
				require.True(t, ok, "stack = %v", panicRecord["stack"])
				assert.Contains(t, stack, "goroutine")
				assert.Contains(t, stack, "recovery.go")
			} else {
				assert.Nil(t, panicRecord, "records = %v", records)
			}

			if test.wantCompletedStatus != 0 {
				require.NotNil(t, completedRecord, "records = %v", records)
				assert.Equal(t, float64(test.wantCompletedStatus), completedRecord["status"])
			}
		})
	}
}

func TestRecoveryOptions(t *testing.T) {
	tests := []struct {
		name      string
		options   func(*slog.Logger) []middleware.RecoveryConfig
		wantPanic string
	}{
		{
			name:    "no arguments uses default logger",
			options: func(*slog.Logger) []middleware.RecoveryConfig { return nil },
		},
		{
			name: "one argument uses configured logger",
			options: func(logger *slog.Logger) []middleware.RecoveryConfig {
				return []middleware.RecoveryConfig{{Logger: logger}}
			},
		},
		{
			name: "multiple arguments panic",
			options: func(logger *slog.Logger) []middleware.RecoveryConfig {
				return []middleware.RecoveryConfig{{Logger: logger}, {}}
			},
			wantPanic: "middleware: Recovery accepts at most one RecoveryConfig",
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
					middleware.Recovery(test.options(logger)...)
				})
				return
			}

			engine := rest.New(rest.Options{Middleware: []rest.Middleware{
				middleware.Recovery(test.options(logger)...),
			}})
			engine.Get("/", func(*rest.Context) error { panic("boom") })
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))

			assert.Equal(t, http.StatusInternalServerError, resp.Code)
			assert.JSONEq(t, `{"message":"Internal Server Error"}`, resp.Body.String())
			assert.Contains(t, out.String(), `"msg":"request panic"`)
		})
	}
}

func TestRecoveryCommittedResponse(t *testing.T) {
	tests := []struct {
		name           string
		handler        rest.Handler
		wantStatus     int
		wantBody       string
		wantPanicLog   bool
		wantPanicValue string
	}{
		{
			name: "aborts after partial write",
			handler: func(c *rest.Context) error {
				_, _ = c.Write([]byte("partial"))
				panic("late")
			},
			wantStatus:     http.StatusOK,
			wantBody:       "partial",
			wantPanicLog:   true,
			wantPanicValue: "late",
		},
		{
			name: "aborts after header commit",
			handler: func(c *rest.Context) error {
				c.WriteHeader(http.StatusAccepted)
				panic("after header")
			},
			wantStatus:     http.StatusAccepted,
			wantBody:       "",
			wantPanicLog:   true,
			wantPanicValue: "after header",
		},
		{
			name:       "passes through ErrAbortHandler before commit",
			handler:    func(*rest.Context) error { panic(http.ErrAbortHandler) },
			wantStatus: http.StatusOK,
			wantBody:   "",
		},
		{
			name: "passes through ErrAbortHandler after commit",
			handler: func(c *rest.Context) error {
				_, _ = c.Write([]byte("partial"))
				panic(http.ErrAbortHandler)
			},
			wantStatus: http.StatusOK,
			wantBody:   "partial",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&out, nil))
			engine := rest.New(rest.Options{Middleware: []rest.Middleware{
				middleware.Recovery(middleware.RecoveryConfig{Logger: logger}),
			}})
			engine.Get("/", test.handler)

			resp := httptest.NewRecorder()
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))
			}()

			assert.Equal(t, http.ErrAbortHandler, recovered)
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())

			records := recoveryDecodeRecords(t, out.Bytes())
			panicRecord := recoveryFindRecord(records, "request panic")
			if test.wantPanicLog {
				require.NotNil(t, panicRecord, "records = %v", records)
				assert.Equal(t, test.wantPanicValue, panicRecord["panic"])
				stack, ok := panicRecord["stack"].(string)
				require.True(t, ok, "stack = %v", panicRecord["stack"])
				assert.Contains(t, stack, "goroutine")
				assert.Contains(t, stack, "recovery.go")
			} else {
				assert.Nil(t, panicRecord, "records = %v", records)
				assert.Empty(t, out.Bytes())
			}
		})
	}
}

func recoveryDecodeRecords(t *testing.T, data []byte) []map[string]any {
	t.Helper()

	var records []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var record map[string]any
		require.NoError(t, json.Unmarshal(line, &record))
		records = append(records, record)
	}

	return records
}

func recoveryFindRecord(records []map[string]any, msg string) map[string]any {
	for _, record := range records {
		if record["msg"] == msg {
			return record
		}
	}

	return nil
}
