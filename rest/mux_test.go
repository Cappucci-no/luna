package rest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

func quietLogs(t *testing.T) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

func captureLogs(t *testing.T, buffer *bytes.Buffer) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buffer, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

func newMux(options ...rest.Options) *rest.Mux {
	opts := rest.Options{}
	if len(options) != 0 {
		opts = options[0]
	}

	return rest.New(opts)
}

func serveStandard(t *testing.T, mux *rest.Mux) *rest.Mux {
	t.Helper()

	return mux
}

func serve(mux *rest.Mux, method, target, contentType, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	return response
}

func TestReplies(t *testing.T) {
	for _, test := range []struct {
		name    string
		handler rest.Handler
		status  int
		body    string
	}{
		{"JSON", func(c *rest.Context) error { return c.JSON(map[string]int{"id": 1}) }, 200, `{"id":1}`},
		{"JSON created", func(c *rest.Context) error { return c.Status(201).JSON("created") }, 201, `"created"`},
		{"Text", func(c *rest.Context) error { return c.Text("hello") }, 200, "hello"},
		{"HTML", func(c *rest.Context) error { return c.HTML("<b>hi</b>") }, 200, "<b>hi</b>"},
		{"NoContent", func(c *rest.Context) error { return c.NoContent() }, 204, ""},
		{"ResetContent", func(c *rest.Context) error { return c.Status(205).Text("omitted") }, 205, ""},
		{"NotModified", func(c *rest.Context) error { return c.Status(304).Text("omitted") }, 304, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Router.Get("/", test.handler)
			handler := serveStandard(t, mux)

			response := serve(handler, "GET", "/", "", "")
			if response.Code != test.status || response.Body.String() != test.body {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestStandardMissesUseStandardSemantics(t *testing.T) {
	for _, test := range []struct {
		name   string
		method string
		path   string
		status int
		body   string
		allow  string
	}{
		{"missing route", "GET", "/missing", 404, "404 page not found\n", ""},
		{"method mismatch", "POST", "/users", 405, "Method Not Allowed\n", "GET, HEAD"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Router.Get("/users", func(c *rest.Context) error { return c.NoContent() })
			handler := serveStandard(t, mux)

			response := serve(handler, test.method, test.path, "", "")
			if response.Code != test.status || response.Body.String() != test.body {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}

			if test.allow != "" && response.Header().Get("Allow") != test.allow {
				t.Fatalf("Allow: %q", response.Header().Get("Allow"))
			}
		})
	}
}

func TestBusinessErrorBecomesJSON500(t *testing.T) {
	mux := newMux()
	mux.Router.Get("/", func(c *rest.Context) error { return errors.New("secret") })
	handler := serveStandard(t, mux)

	response := serve(handler, "GET", "/", "", "")
	if response.Code != 500 || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

type createUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (f *createUser) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required),
		rule.Field(&f.Email, rule.Required, rule.Email),
	)
}

func TestJSONBinding(t *testing.T) {
	mux := newMux()
	mux.Router.Post("/users", func(c *rest.Context) error {
		input := new(createUser)
		if err := c.Req.BindInto(input); err != nil {
			return err
		}

		return c.JSON(input)
	})
	handler := serveStandard(t, mux)

	response := serve(handler, "POST", "/users", "application/json", `{"name":"Ada","email":"ada@example.com"}`)
	if response.Code != 200 || response.Body.String() != `{"name":"Ada","email":"ada@example.com"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestValidationErrorBecomes422(t *testing.T) {
	mux := newMux()
	mux.Router.Post("/users", func(c *rest.Context) error {
		_, err := c.Req.Validate[createUser]()

		return err
	})
	handler := serveStandard(t, mux)

	response := serve(handler, "POST", "/users", "application/json", `{"email":"bad"}`)
	if response.Code != 422 {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestConcurrentRequests(t *testing.T) {
	mux := newMux()
	mux.Router.Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })
	handler := serveStandard(t, mux)

	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			id := strconv.Itoa(i)
			response := serve(handler, "GET", "/users/"+id, "", "")
			if response.Code != 200 || response.Body.String() != id {
				t.Errorf("concurrent: %d %q", response.Code, response.Body.String())
			}
		})
	}

	group.Wait()
}

type accessRecord struct {
	Level      string  `json:"level"`
	Message    string  `json:"msg"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Route      string  `json:"route"`
	Status     int     `json:"status"`
	DurationMS float64 `json:"duration_ms"`
}

func accessLines(t *testing.T, buffer *bytes.Buffer) []accessRecord {
	t.Helper()

	var records []accessRecord
	for _, line := range strings.Split(strings.TrimSpace(buffer.String()), "\n") {
		if line == "" {
			continue
		}

		var record accessRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		if record.Message != "request completed" {
			continue
		}
		records = append(records, record)
	}

	return records
}

func TestAccessLogRecordsCompletedRequest(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
	}})
	mux.Get("/users/{id}", func(c *rest.Context) error { return c.Text("ok") })

	response := serve(serveStandard(t, mux), "GET", "/users/42", "", "")
	if response.Code != 200 {
		t.Fatalf("status = %d, want 200", response.Code)
	}

	records := accessLines(t, &out)
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1: %+v", len(records), records)
	}

	record := records[0]
	if record.Message != "request completed" {
		t.Fatalf("message = %q", record.Message)
	}
	if record.Level != "INFO" {
		t.Fatalf("level = %q, want INFO", record.Level)
	}
	if record.Method != "GET" || record.Path != "/users/42" || record.Route != "/users/{id}" {
		t.Fatalf("request = %+v", record)
	}
	if record.Status != 200 {
		t.Fatalf("status = %d, want 200", record.Status)
	}
	if record.DurationMS < 0 {
		t.Fatalf("duration = %v, want non-negative", record.DurationMS)
	}
}

func TestAccessLogLevelFollowsStatus(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
	}})
	mux.Get("/warn", func(c *rest.Context) error { return c.Status(404).JSON(map[string]string{"error": "missing"}) })
	mux.Get("/error", func(c *rest.Context) error { return errors.New("kaput") })

	handler := serveStandard(t, mux)
	serve(handler, "GET", "/warn", "", "")
	serve(handler, "GET", "/error", "", "")

	records := accessLines(t, &out)
	if len(records) != 2 {
		t.Fatalf("records = %d, want 2: %+v", len(records), records)
	}
	if records[0].Level != "WARN" || records[0].Status != 404 {
		t.Fatalf("client error record = %+v", records[0])
	}
	if records[1].Level != "ERROR" || records[1].Status != 500 {
		t.Fatalf("server error record = %+v", records[1])
	}
}

func TestAccessLogReportsAbortedRequestAs500(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
	}})
	mux.Get("/abort", func(c *rest.Context) error { panic(http.ErrAbortHandler) })

	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("recovered = %v, want http.ErrAbortHandler", recovered)
			}
		}()

		serveStandard(t, mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	}()

	records := accessLines(t, &out)
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1: %+v", len(records), records)
	}
	if records[0].Status != 500 || records[0].Level != "ERROR" {
		t.Fatalf("aborted record = %+v", records[0])
	}
}

func TestAccessLogSkipsConfiguredPaths(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
		c.AccessLog.SkipPaths = []string{"/health"}
	}})
	mux.Get("/health", func(c *rest.Context) error { return c.Text("ok") })
	mux.Get("/greeting", func(c *rest.Context) error { return c.Text("hi") })

	handler := serveStandard(t, mux)
	serve(handler, "GET", "/health", "", "")
	if records := accessLines(t, &out); len(records) != 0 {
		t.Fatalf("skipped path recorded: %+v", records)
	}

	serve(handler, "GET", "/greeting", "", "")
	records := accessLines(t, &out)
	if len(records) != 1 || records[0].Path != "/greeting" {
		t.Fatalf("records = %+v", records)
	}
}

func TestNewSnapshotsAccessLogSkipPaths(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	skipPaths := []string{"/health"}
	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
		c.AccessLog.SkipPaths = skipPaths
	}})
	skipPaths[0] = "/changed"
	mux.Get("/health", func(c *rest.Context) error { return c.Text("ok") })
	mux.Get("/changed", func(c *rest.Context) error { return c.Text("changed") })

	handler := serveStandard(t, mux)
	serve(handler, "GET", "/health", "", "")
	if records := accessLines(t, &out); len(records) != 0 {
		t.Fatalf("health path recorded after caller changed source slice: %+v", records)
	}

	serve(handler, "GET", "/changed", "", "")
	records := accessLines(t, &out)
	if len(records) != 1 || records[0].Path != "/changed" {
		t.Fatalf("records = %+v", records)
	}
}

func TestAccessLogIsOffByDefault(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux()
	mux.Get("/greeting", func(c *rest.Context) error { return c.Text("hi") })

	serve(serveStandard(t, mux), "GET", "/greeting", "", "")
	if records := accessLines(t, &out); len(records) != 0 {
		t.Fatalf("records written while disabled: %+v", records)
	}
}

func benchmarkRequest(method, target string) *http.Request {
	request := httptest.NewRequest(method, target, nil)

	return request
}

func BenchmarkStaticText(b *testing.B) {
	mux := rest.New(rest.Options{Routes: func(r *rest.Router) {
		r.Get("/static", func(c *rest.Context) error { return c.Text("Hello, World!") })
	}})
	request := benchmarkRequest(http.MethodGet, "/static")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkServeMuxStatic(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Hello, World!")
	})
	request := benchmarkRequest(http.MethodGet, "/static")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkParamText(b *testing.B) {
	mux := rest.New(rest.Options{Routes: func(r *rest.Router) {
		r.Get("/users/{id}", func(c *rest.Context) error { return c.Text("user " + c.Req.Param("id")) })
	}})
	request := benchmarkRequest(http.MethodGet, "/users/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkServeMuxParamText(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "user "+r.PathValue("id"))
	})
	request := benchmarkRequest(http.MethodGet, "/users/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkParamJSON(b *testing.B) {
	mux := rest.New(rest.Options{Routes: func(r *rest.Router) {
		r.Get("/json/{id}", func(c *rest.Context) error {
			return c.JSON(map[string]string{"id": c.Req.Param("id"), "name": "luna"})
		})
	}})
	request := benchmarkRequest(http.MethodGet, "/json/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkServeMuxParamJSON(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /json/{id}", func(w http.ResponseWriter, r *http.Request) {
		body, err := json.Marshal(map[string]string{"id": r.PathValue("id"), "name": "luna"})
		if err != nil {
			panic(err)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
	})
	request := benchmarkRequest(http.MethodGet, "/json/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}
