package rest_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestResponseReplacementRestoresStatusAndMetadata(t *testing.T) {
	mux := newMux()
	mux.Get("/redirect", func(c *rest.Context) error {
		if err := c.Redirect("/old"); err != nil {
			return err
		}

		return c.JSON("ok")
	})
	mux.Get("/custom-type", func(c *rest.Context) error {
		if err := c.JSON("ok"); err != nil {
			return err
		}
		c.Header("Content-Type", "application/custom")

		return nil
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/redirect", "", "")
	if response.Code != http.StatusOK || response.Body.String() != `"ok"` {
		t.Fatalf("redirect replacement: %d %q", response.Code, response.Body.String())
	}
	if response.Header().Get("Location") != "" {
		t.Fatalf("stale Location: %q", response.Header().Get("Location"))
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type: %q", got)
	}

	response = serve(engine, http.MethodGet, "/custom-type", "", "")
	if got := response.Header().Get("Content-Type"); got != "application/custom" {
		t.Fatalf("explicit Content-Type: %q", got)
	}
}

func TestResponseReplacementUsesNewDefaultStatus(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		if err := c.NoContent(); err != nil {
			return err
		}

		return c.JSON(map[string]string{"message": "ok"})
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/", "", "")
	if response.Code != http.StatusOK || response.Body.String() != `{"message":"ok"}` {
		t.Fatalf("replacement: code=%d body=%q", response.Code, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type: %q", got)
	}
}

func TestResponseExplicitStatusStillSkipsBody(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		return c.Status(http.StatusNoContent).JSON(map[string]string{"message": "ignored"})
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodGet, "/", "", "")
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("explicit status: code=%d body=%q", response.Code, response.Body.String())
	}
}

func TestResponseHeadAndBodylessStatuses(t *testing.T) {
	var produced bool
	var writeErr error

	mux := newMux()
	mux.Get("/text", func(c *rest.Context) error { return c.Text("hello") })
	mux.Get("/stream", func(c *rest.Context) error {
		return c.StreamFunc(func(r *rest.Response) error {
			produced = true
			_, err := r.Write([]byte("data"))
			return err
		})
	})
	mux.Get("/no-content", func(c *rest.Context) error {
		if err := c.NoContent(); err != nil {
			return err
		}
		_, writeErr = c.Write([]byte("ignored"))

		return nil
	})
	engine := serveStandard(t, mux)

	response := serve(engine, http.MethodHead, "/text", "", "")
	if response.Code != http.StatusOK || response.Body.Len() != 0 || response.Header().Get("Content-Length") != "5" {
		t.Fatalf("HEAD text: code=%d body=%q length=%q", response.Code, response.Body.String(), response.Header().Get("Content-Length"))
	}

	response = serve(engine, http.MethodHead, "/stream", "", "")
	if response.Code != http.StatusOK || response.Body.Len() != 0 || produced {
		t.Fatalf("HEAD stream: code=%d body=%q produced=%v", response.Code, response.Body.String(), produced)
	}

	response = serve(engine, http.MethodGet, "/no-content", "", "")
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("204 write: code=%d body=%q", response.Code, response.Body.String())
	}
	if !errors.Is(writeErr, http.ErrBodyNotAllowed) {
		t.Fatalf("204 write error: %v", writeErr)
	}
}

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
