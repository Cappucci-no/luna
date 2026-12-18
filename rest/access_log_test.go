package rest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

func accessLogs(t *testing.T, output *bytes.Buffer) []map[string]any {
	t.Helper()

	var logs []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		if line == "" {
			continue
		}
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log %q: %v", line, err)
		}
		if entry["msg"] == "request completed" {
			logs = append(logs, entry)
		}
	}

	return logs
}

func captureLogsAt(t *testing.T, output *bytes.Buffer, level slog.Level) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(output, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

func loggedConfig(c *rest.Config) {
	c.AccessLog = true
	c.RequestID = true
}

func TestAccessLogFollowsExplicitLevel(t *testing.T) {
	for _, test := range []struct {
		name     string
		access   slog.Level
		level    slog.Level
		wantLogs int
		want     string
	}{
		{"debug enabled", slog.LevelDebug, slog.LevelDebug, 1, "DEBUG"},
		{"warn above debug", slog.LevelWarn, slog.LevelDebug, 1, "WARN"},
		{"info enabled", slog.LevelInfo, slog.LevelInfo, 1, "INFO"},
		{"debug below info", slog.LevelDebug, slog.LevelInfo, 0, ""},
		{"info below warn", slog.LevelInfo, slog.LevelWarn, 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			captureLogsAt(t, &output, test.level)

			mux := newMux(rest.Options{
				Config: func(c *rest.Config) { c.AccessLog = true; c.AccessLogLevel = test.access },
			})
			mux.Get("/", func(c *rest.Context) error { return c.Text("ok") })

			if response := serve(mux, http.MethodGet, "/", "", ""); response.Code != http.StatusOK {
				t.Fatalf("status = %d", response.Code)
			}

			logs := accessLogs(t, &output)
			if len(logs) != test.wantLogs {
				t.Fatalf("access logs = %v, want %d", logs, test.wantLogs)
			}
			if test.wantLogs == 1 && logs[0]["level"] != test.want {
				t.Fatalf("access log level = %v, want %s", logs[0]["level"], test.want)
			}
		})
	}
}

func TestAccessLogRecordsCompletedRequest(t *testing.T) {
	var output bytes.Buffer
	captureLogsAt(t, &output, slog.LevelInfo)

	mux := newMux(rest.Options{Config: loggedConfig})
	mux.Get("/users/{id}", func(c *rest.Context) error {
		return c.Text("user " + c.Req.Param("id"))
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/users/42", "", "")
	if response.Code != http.StatusOK || response.Body.String() != "user 42" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}

	logs := accessLogs(t, &output)
	if len(logs) != 1 {
		t.Fatalf("access logs = %v, want one", logs)
	}
	entry := logs[0]
	for key, want := range map[string]any{
		"level":      "INFO",
		"msg":        "request completed",
		"method":     "GET",
		"path":       "/users/42",
		"status":     float64(http.StatusOK),
		"route":      "/users/{id}",
		"size":       float64(len("user 42")),
		"request_id": response.Header().Get(rest.RequestIDHeader),
	} {
		if entry[key] != want {
			t.Errorf("access log %s = %v, want %v; entry: %v", key, entry[key], want, entry)
		}
	}
	if duration, ok := entry["duration_ms"].(float64); !ok || duration < 0 {
		t.Errorf("access log duration_ms = %v, want a non-negative number", entry["duration_ms"])
	}
}

func TestAccessLogUsesFinalStatusAtTheConfiguredEnvironmentsLevel(t *testing.T) {
	conflict := errors.New("conflict")
	boom := errors.New("boom")

	for _, test := range []struct {
		name   string
		method string
		path   string
		route  func(*rest.Router)
		status int
	}{
		{
			name:   "unmatched route",
			method: http.MethodGet,
			path:   "/missing",
			status: http.StatusNotFound,
		},
		{
			name:   "method mismatch",
			method: http.MethodPost,
			path:   "/only-get",
			route: func(r *rest.Router) {
				r.Get("/only-get", func(c *rest.Context) error { return c.NoContent() })
			},
			status: http.StatusMethodNotAllowed,
		},
		{
			name:   "mapped handler error",
			method: http.MethodGet,
			path:   "/conflict",
			route: func(r *rest.Router) {
				r.Get("/conflict", func(c *rest.Context) error { return conflict })
			},
			status: http.StatusConflict,
		},
		{
			name:   "unexpected handler error",
			method: http.MethodGet,
			path:   "/boom",
			route: func(r *rest.Router) {
				r.Get("/boom", func(c *rest.Context) error { return boom })
			},
			status: http.StatusInternalServerError,
		},
		{
			name:   "explicit not found",
			method: http.MethodGet,
			path:   "/gone",
			route: func(r *rest.Router) {
				r.Get("/gone", func(c *rest.Context) error { return c.Status(http.StatusNotFound).Text("gone") })
			},
			status: http.StatusNotFound,
		},
		{
			name:   "recovered handler panic",
			method: http.MethodGet,
			path:   "/panic",
			route: func(r *rest.Router) {
				r.Get("/panic", func(*rest.Context) error { panic("boom") })
			},
			status: http.StatusInternalServerError,
		},
		{
			name:   "redirect declaration",
			method: http.MethodGet,
			path:   "/old",
			route: func(r *rest.Router) {
				r.Get("/old", func(c *rest.Context) error { return c.Redirect("/new") })
			},
			status: http.StatusFound,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			captureLogsAt(t, &output, slog.LevelInfo)

			mux := newMux(rest.Options{
				Config: loggedConfig,
				Routes: test.route,
				Errors: func(e *rest.Errors) {
					e.Map(conflict, http.StatusConflict)
				},
			})

			response := serve(serveStandard(t, mux), test.method, test.path, "", "")
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			logs := accessLogs(t, &output)
			if len(logs) != 1 {
				t.Fatalf("access logs = %v, want one", logs)
			}
			entry := logs[0]
			if entry["level"] != "INFO" || entry["status"] != float64(test.status) ||
				entry["method"] != test.method || entry["path"] != test.path {
				t.Fatalf("access log = %v", entry)
			}
		})
	}
}

func TestAccessLogReportsAbortedRequestAs500(t *testing.T) {
	var output bytes.Buffer
	captureLogsAt(t, &output, slog.LevelInfo)

	mux := newMux(rest.Options{Config: loggedConfig})
	mux.Get("/abort", func(*rest.Context) error { panic(http.ErrAbortHandler) })
	handler := serveStandard(t, mux)

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	}()
	if recovered != http.ErrAbortHandler {
		t.Fatalf("recovered = %v, want %v", recovered, http.ErrAbortHandler)
	}

	logs := accessLogs(t, &output)
	if len(logs) != 1 {
		t.Fatalf("access logs = %v, want one", logs)
	}
	if logs[0]["level"] != "INFO" || logs[0]["status"] != float64(http.StatusInternalServerError) {
		t.Fatalf("access log = %v", logs[0])
	}
}

func TestAccessLogRecordsStreamingResponse(t *testing.T) {
	var output bytes.Buffer
	captureLogsAt(t, &output, slog.LevelInfo)

	mux := newMux(rest.Options{Config: loggedConfig})
	mux.Get("/stream/{name}", func(c *rest.Context) error {
		return c.StreamFunc(func(r *rest.Response) error {
			if _, err := r.WriteString("hello "); err != nil {
				return err
			}
			_, err := r.WriteString("stream")
			return err
		})
	}).Timeout(time.Second)

	response := serve(serveStandard(t, mux), http.MethodGet, "/stream/demo", "", "")
	if response.Code != http.StatusOK || response.Body.String() != "hello stream" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}

	logs := accessLogs(t, &output)
	if len(logs) != 1 {
		t.Fatalf("access logs = %v, want one", logs)
	}
	entry := logs[0]
	if entry["status"] != float64(http.StatusOK) || entry["size"] != float64(len("hello stream")) ||
		entry["route"] != "/stream/{name}" || entry["level"] != "INFO" ||
		entry["request_id"] != response.Header().Get(rest.RequestIDHeader) {
		t.Fatalf("access log = %v", entry)
	}
}

func TestAccessLogDisabledEvenAtDebug(t *testing.T) {
	var output bytes.Buffer
	captureLogsAt(t, &output, slog.LevelDebug)
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error { return c.NoContent() })
	serve(mux, http.MethodGet, "/", "", "")
	if entries := accessLogs(t, &output); len(entries) != 0 {
		t.Fatal(entries)
	}
}
