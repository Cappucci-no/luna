package rest_test

import (
	"errors"

	"net/http"

	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestResponseOnResponseRunsOnce(t *testing.T) {
	mux := newMux()
	var calls int
	mux.Get("/", func(c *rest.Context) error {
		c.OnResponse(func(r *rest.Response) {
			calls++
			r.Header("X-Final", "yes")
		})

		return c.Text("ok")
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/", "", "")
	if response.Code != http.StatusOK || response.Body.String() != "ok" || calls != 1 {
		t.Fatalf("finalizer: code=%d body=%q calls=%d", response.Code, response.Body.String(), calls)
	}
	if response.Header().Get("X-Final") != "yes" {
		t.Fatalf("finalizer header: %v", response.Header())
	}
}

func TestResponseFinalizerPanicFallsBackWithoutRerunning(t *testing.T) {
	mux := newMux()
	var calls int
	mux.Get("/", func(c *rest.Context) error {
		c.OnResponse(func(*rest.Response) {
			calls++
			panic("finalizer failed")
		})

		return c.Text("ok")
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || calls != 1 {
		t.Fatalf("finalizer panic: code=%d calls=%d body=%q", response.Code, calls, response.Body.String())
	}
}

func TestResponseErrorHandlerIsNotInvokedTwice(t *testing.T) {
	var handled int
	mux := newMux(rest.Options{
		ErrorHandler: func(c *rest.Context, _ error) {
			handled++
			_ = c.Status(http.StatusInternalServerError).Text("handled")
		},
	})
	mux.Get("/", func(c *rest.Context) error {
		c.OnResponse(func(*rest.Response) { panic("finalizer failed") })

		return errors.New("boom")
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || handled != 1 {
		t.Fatalf("error handler: code=%d handled=%d body=%q", response.Code, handled, response.Body.String())
	}
}

func TestResponseRejectsEngineOwnedFraming(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		c.Header("Transfer-Encoding", "chunked")

		return c.Text("ok")
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("framing validation: code=%d body=%q", response.Code, response.Body.String())
	}
}

func TestResponseValidatesFinalizerFraming(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		c.OnResponse(func(r *rest.Response) {
			r.Header("Transfer-Encoding", "chunked")
		})

		return c.Text("ok")
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("finalizer framing validation: code=%d body=%q", response.Code, response.Body.String())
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
