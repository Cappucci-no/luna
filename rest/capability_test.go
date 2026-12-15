package rest_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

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

func TestHTTPWriterExposesFlushOnlyWhenAvailable(t *testing.T) {
	var hasFlush bool
	stub := stubMux(t, func(c *rest.Context) error {
		_, hasFlush = c.Response.HTTPWriter().(http.Flusher)

		return c.Text("ok")
	})
	writer := &bareWriter{header: make(http.Header)}
	stub.endpoint(writer, bareReader{})

	if hasFlush {
		t.Fatal("HTTPWriter advertises flush without an engine flusher")
	}

	var flushErr error
	stub = stubMux(t, func(c *rest.Context) error {
		if err := c.Text("ok"); err != nil {
			return err
		}
		_, hasFlush = c.Response.HTTPWriter().(http.Flusher)
		flushErr = http.NewResponseController(c.Response.HTTPWriter()).Flush()

		return nil
	})
	flushing := &flushingWriter{bareWriter: bareWriter{header: make(http.Header)}}
	stub.endpoint(flushing, bareReader{})

	if !hasFlush || flushErr != nil || !flushing.flushed {
		t.Fatalf("flushing writer: capability=%v err=%v flushed=%v", hasFlush, flushErr, flushing.flushed)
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
