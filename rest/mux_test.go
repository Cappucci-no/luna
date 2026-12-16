package rest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
	"github.com/Cappucci-no/luna/rest/engine/native"
	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

// quietLogs silences the process logger for one test. The framework logs through
// slog.Default, so a test captures output by installing a handler here.
func quietLogs(t *testing.T) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

// captureLogs routes the process logger into buffer for one test.
func captureLogs(t *testing.T, buffer *bytes.Buffer) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buffer, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

// newMux builds a Mux with quiet logging for route registration in a test.
func newMux(options ...rest.Options) *rest.Mux {
	opts := rest.Options{}
	if len(options) != 0 {
		opts = options[0]
	}

	return rest.New(opts)
}

// serveStandard registers mux's routes on the standard engine and returns it.
func serveStandard(t *testing.T, mux *rest.Mux) *native.Standard {
	t.Helper()

	engine, err := native.NewStandard()
	if err != nil {
		t.Fatal(err)
	}
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}

	return engine
}

// serve runs one request through the standard engine.
func serve(engine *native.Standard, method, target, contentType, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)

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
			mux.NewRouter().Get("/", test.handler)
			engine := serveStandard(t, mux)

			response := serve(engine, "GET", "/", "", "")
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
			mux.NewRouter().Get("/users", func(c *rest.Context) error { return c.NoContent() })
			engine := serveStandard(t, mux)

			response := serve(engine, test.method, test.path, "", "")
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
	mux.NewRouter().Get("/", func(c *rest.Context) error { return errors.New("secret") })
	engine := serveStandard(t, mux)

	response := serve(engine, "GET", "/", "", "")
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
	mux.NewRouter().Post("/users", func(c *rest.Context) error {
		input := new(createUser)
		if err := c.Req.BindInto(input); err != nil {
			return err
		}

		return c.JSON(input)
	})
	engine := serveStandard(t, mux)

	response := serve(engine, "POST", "/users", "application/json", `{"name":"Ada","email":"ada@example.com"}`)
	if response.Code != 200 || response.Body.String() != `{"name":"Ada","email":"ada@example.com"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestValidationErrorBecomes422(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Post("/users", func(c *rest.Context) error {
		_, err := c.Req.Validate[createUser]()

		return err
	})
	engine := serveStandard(t, mux)

	response := serve(engine, "POST", "/users", "application/json", `{"email":"bad"}`)
	if response.Code != 422 {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestConcurrentRequests(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })
	engine := serveStandard(t, mux)

	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			id := strconv.Itoa(i)
			response := serve(engine, "GET", "/users/"+id, "", "")
			if response.Code != 200 || response.Body.String() != id {
				t.Errorf("concurrent: %d %q", response.Code, response.Body.String())
			}
		})
	}

	group.Wait()
}

// accessRecord is the shape the request pipeline writes through slog.
type accessRecord struct {
	Level      string  `json:"level"`
	Message    string  `json:"msg"`
	Method     string  `json:"method"`
	Path       string  `json:"path"`
	Route      string  `json:"route"`
	Status     int     `json:"status"`
	DurationMS float64 `json:"duration_ms"`
}

// accessLines decodes the records captured by captureLogs.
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

	engine := serveStandard(t, mux)
	serve(engine, "GET", "/warn", "", "")
	serve(engine, "GET", "/error", "", "")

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

func TestAccessLogSkipsConfiguredPaths(t *testing.T) {
	var out bytes.Buffer
	captureLogs(t, &out)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.AccessLog.Enabled = true
		c.AccessLog.SkipPaths = []string{"/health"}
	}})
	mux.Get("/health", func(c *rest.Context) error { return c.Text("ok") })
	mux.Get("/greeting", func(c *rest.Context) error { return c.Text("hi") })

	engine := serveStandard(t, mux)
	serve(engine, "GET", "/health", "", "")
	if records := accessLines(t, &out); len(records) != 0 {
		t.Fatalf("skipped path recorded: %+v", records)
	}

	serve(engine, "GET", "/greeting", "", "")
	records := accessLines(t, &out)
	if len(records) != 1 || records[0].Path != "/greeting" {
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

// businessServices stands in for an application's own dependency container. The
// framework stores the value without inspecting it.
type businessServices struct{ Name string }

// newBusinessMux builds a Mux served by the capability-free stub engine, so a
// single request can be dispatched straight through the endpoint.
func newBusinessMux(t *testing.T, handler rest.Handler) (*stubEngine, *rest.Mux) {
	t.Helper()

	stub := &stubEngine{}
	mux := rest.New(rest.Options{
		Config: func(c *rest.Config) { c.MaxBodyBytes = 0 },
		Engine: func() (engine.Engine, error) { return stub, nil },
	})
	mux.Get("/", handler)

	if _, err := mux.Engine(); err != nil {
		t.Fatal(err)
	}

	return stub, mux
}

// stubEngine records what the Mux registers and dispatches through the bare views
// below, which implement no optional capability.
type stubEngine struct {
	patterns []engine.Pattern
	endpoint engine.Endpoint
}

func (e *stubEngine) Handle(pattern engine.Pattern, endpoint engine.Endpoint) {
	e.patterns = append(e.patterns, pattern)
	e.endpoint = endpoint
}

func (e *stubEngine) Serve(net.Listener) error       { return nil }
func (e *stubEngine) Shutdown(context.Context) error { return nil }
func (e *stubEngine) Close() error                   { return nil }

// bareReader is an engine.RequestReader with no optional capability.
type bareReader struct {
	contentType string
}

func (bareReader) Context() context.Context { return context.Background() }
func (bareReader) Method() string           { return http.MethodGet }
func (bareReader) Path() string             { return "/" }
func (bareReader) Host() string             { return "" }
func (bareReader) RawQuery() string         { return "" }
func (bareReader) Scheme() string           { return "http" }
func (bareReader) RemoteAddr() string       { return "" }
func (r bareReader) Header(key string) string {
	if key == "Content-Type" {
		return r.contentType
	}

	return ""
}
func (bareReader) HeaderValues(string) []string { return nil }
func (bareReader) Param(string) string          { return "" }
func (bareReader) Body() io.Reader              { return bytes.NewReader(nil) }

// bareWriter is an engine.ResponseWriter with no optional capability.
type bareWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (w *bareWriter) SetHeader(key, value string) { w.header.Set(key, value) }
func (w *bareWriter) AddHeader(key, value string) { w.header.Add(key, value) }
func (w *bareWriter) DelHeader(key string)        { w.header.Del(key) }
func (w *bareWriter) WriteHeader(status int)      { w.status = status }
func (w *bareWriter) Write(data []byte) (int, error) {
	return w.body.Write(data)
}
func (w *bareWriter) WriteString(s string) (int, error) {
	return w.body.WriteString(s)
}

// flushingWriter is a bareWriter with real flush support.
type flushingWriter struct {
	bareWriter
	flushed bool
}

func (w *flushingWriter) CanFlush() bool { return true }
func (w *flushingWriter) Flush() error {
	w.flushed = true
	return nil
}

// stubMux registers handler on a Mux served by a stubEngine and returns the engine.
func stubMux(t *testing.T, handler rest.Handler) *stubEngine {
	t.Helper()

	stub := &stubEngine{}
	mux := newMux(rest.Options{
		Config: func(c *rest.Config) { c.MaxBodyBytes = 0 },
		Engine: func() (engine.Engine, error) { return stub, nil },
	})
	mux.Get("/", handler)

	if _, err := mux.Engine(); err != nil {
		t.Fatal(err)
	}

	return stub
}

func TestCapabilitiesAreOptional(t *testing.T) {
	var fileErr, handlerErr, flushErr error
	stub := stubMux(t, func(c *rest.Context) error {
		fileErr = c.File("x.txt")
		flushErr = c.Flush()
		handlerErr = rest.WrapHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))(c)

		return c.NoContent()
	})

	writer := &bareWriter{header: make(http.Header)}
	stub.endpoint(writer, bareReader{})

	for name, err := range map[string]error{"file": fileErr, "handler": handlerErr, "flush": flushErr} {
		if !errors.Is(err, rest.ErrNotSupported) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestEngineIsRequired(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error { return c.NoContent() })

	if _, err := mux.Engine(); !errors.Is(err, rest.ErrNoEngine) {
		t.Fatalf("engine: %v", err)
	}
}

func TestEngineRunsOnce(t *testing.T) {
	calls := 0
	stub := &stubEngine{}
	mux := newMux(rest.Options{
		Config: func(c *rest.Config) { c.MaxBodyBytes = 0 },
		Engine: func() (engine.Engine, error) {
			calls++

			return stub, nil
		},
	})
	mux.Get("/", func(c *rest.Context) error { return c.NoContent() })

	first, err := mux.Engine()
	if err != nil {
		t.Fatal(err)
	}

	second, err := mux.Engine()
	if err != nil || first != second || calls != 1 {
		t.Fatalf("engine: %v %v calls=%d", first, second, calls)
	}
}

func TestMissingFormParserReportsNotSupported(t *testing.T) {
	var formErr error
	stub := stubMux(t, func(c *rest.Context) error {
		var input struct {
			Name string `form:"name"`
		}
		formErr = c.Req.BindFormInto(&input)

		return formErr
	})

	writer := &bareWriter{header: make(http.Header)}
	stub.endpoint(writer, bareReader{contentType: "application/x-www-form-urlencoded"})

	if !errors.Is(formErr, rest.ErrNotSupported) {
		t.Fatalf("form: %v", formErr)
	}

	if writer.status != http.StatusInternalServerError {
		t.Fatalf("status: %d", writer.status)
	}
}
