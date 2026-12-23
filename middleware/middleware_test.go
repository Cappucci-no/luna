package middleware_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/middleware"
	"github.com/Cappucci-no/luna/rest"
)

func accessLogEntry(t *testing.T, output string) map[string]any {
	t.Helper()

	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log %q: %v", line, err)
		}
		if entry["msg"] == "request completed" {
			return entry
		}
	}
	t.Fatalf("missing access log in %q", output)

	return nil
}

func TestAccessLogRecordsRequestMetadata(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	kernel := rest.New(rest.Options{
		Routes: func(r *rest.Router) {
			r.Get("/users/{id}", func(c *rest.Context) error {
				return c.Status(http.StatusCreated).JSON(map[string]string{"id": c.Req.Param("id")})
			})
		},
		Middleware: func(chain *rest.Chain) {
			chain.Append(middleware.RequestID(), middleware.AccessLog(nil))
		},
	})
	kernel.Logger = logger

	request := httptest.NewRequest(http.MethodGet, "/users/42", nil)
	request.Header.Set(rest.RequestIDHeader, "req-7")
	response := httptest.NewRecorder()
	kernel.ServeHTTP(response, request)

	if response.Code != http.StatusCreated || response.Header().Get(rest.RequestIDHeader) != "req-7" {
		t.Fatalf("response: %d %v", response.Code, response.Header())
	}
	entry := accessLogEntry(t, output.String())
	for key, want := range map[string]any{
		"level":      "INFO",
		"method":     "GET",
		"path":       "/users/42",
		"status":     float64(http.StatusCreated),
		"route":      "/users/{id}",
		"request_id": "req-7",
	} {
		if entry[key] != want {
			t.Errorf("%s = %v, want %v", key, entry[key], want)
		}
	}
	if duration, ok := entry["duration_ms"].(float64); !ok || duration < 0 {
		t.Errorf("duration_ms = %v", entry["duration_ms"])
	}
	if _, ok := entry["size"]; ok {
		t.Errorf("unexpected size field: %v", entry)
	}
}

func TestAccessLogObservesLogicalStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		path   string
		routes func(*rest.Router)
		status int
	}{
		{
			name:   "not found",
			method: http.MethodGet,
			path:   "/missing",
			routes: func(r *rest.Router) {
				r.Get("/only", func(c *rest.Context) error { return c.NoContent() })
			},
			status: http.StatusNotFound,
		},
		{
			name:   "method not allowed",
			method: http.MethodPost,
			path:   "/only",
			routes: func(r *rest.Router) {
				r.Get("/only", func(c *rest.Context) error { return c.NoContent() })
			},
			status: http.StatusMethodNotAllowed,
		},
		{
			name:   "panic",
			method: http.MethodGet,
			path:   "/panic",
			routes: func(r *rest.Router) {
				r.Get("/panic", func(*rest.Context) error { panic("boom") })
			},
			status: http.StatusInternalServerError,
		},
		{
			name:   "committed write",
			method: http.MethodGet,
			path:   "/write",
			routes: func(r *rest.Router) {
				r.Get("/write", func(c *rest.Context) error {
					_, err := c.Write([]byte("hello"))

					return err
				})
			},
			status: http.StatusOK,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))
			kernel := rest.New(rest.Options{
				Routes: tc.routes,
				Middleware: func(chain *rest.Chain) {
					chain.Append(middleware.RequestID(), middleware.AccessLog(logger))
				},
			})

			request := httptest.NewRequest(tc.method, tc.path, nil)
			response := httptest.NewRecorder()
			kernel.ServeHTTP(response, request)

			if response.Code != tc.status {
				t.Fatalf("response: %d, want %d", response.Code, tc.status)
			}
			entry := accessLogEntry(t, output.String())
			if entry["status"] != float64(tc.status) || entry["method"] != tc.method || entry["path"] != tc.path {
				t.Fatalf("log entry = %v", entry)
			}
			if _, ok := entry["size"]; ok {
				t.Fatalf("unexpected size field: %v", entry)
			}
		})
	}
}
