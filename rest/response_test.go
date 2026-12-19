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
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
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
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || calls != 1 {
		t.Fatalf("finalizer panic: code=%d calls=%d body=%q", response.Code, calls, response.Body.String())
	}
}

func TestResponseErrorHandlerIsNotInvokedTwice(t *testing.T) {
	var handled int
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Render = func(c *rest.Context, _ error) error {
			handled++

			return c.Status(http.StatusInternalServerError).Text("handled")
		}
	}})
	mux.Get("/", func(c *rest.Context) error {
		c.OnResponse(func(*rest.Response) { panic("finalizer failed") })

		return errors.New("boom")
	})
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` || handled != 1 {
		t.Fatalf("error handler: code=%d handled=%d body=%q", response.Code, handled, response.Body.String())
	}
}

func TestResponseRejectsEngineOwnedFraming(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		c.Header("Transfer-Encoding", "chunked")

		return c.Text("ok")
	})
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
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
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("finalizer framing validation: code=%d body=%q", response.Code, response.Body.String())
	}
}

func TestHTTPWriterFlushesPendingResponse(t *testing.T) {
	var flushErr error
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		if err := c.Text("ok"); err != nil {
			return err
		}

		flushErr = http.NewResponseController(c.Response.HTTPWriter()).Flush()

		return nil
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/", "", "")
	if flushErr != nil || response.Code != http.StatusOK || response.Body.String() != "ok" {
		t.Fatalf("flush: err=%v code=%d body=%q", flushErr, response.Code, response.Body.String())
	}
}
