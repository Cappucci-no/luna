package rest_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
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
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/redirect", "", "")
	if response.Code != http.StatusOK || response.Body.String() != `"ok"` {
		t.Fatalf("redirect replacement: %d %q", response.Code, response.Body.String())
	}
	if response.Header().Get("Location") != "" {
		t.Fatalf("stale Location: %q", response.Header().Get("Location"))
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type: %q", got)
	}

	response = serve(handler, http.MethodGet, "/custom-type", "", "")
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
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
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
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("explicit status: code=%d body=%q", response.Code, response.Body.String())
	}
}

func TestResponseExplicitStatusSkipsTextBody(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		return c.Status(http.StatusNoContent).Text("ignored")
	})
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("explicit status: code=%d body=%q", response.Code, response.Body.String())
	}
	if got := response.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Fatalf("Content-Type: %q", got)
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
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodHead, "/text", "", "")
	if response.Code != http.StatusOK || response.Body.Len() != 0 || response.Header().Get("Content-Length") != "5" {
		t.Fatalf("HEAD text: code=%d body=%q length=%q", response.Code, response.Body.String(), response.Header().Get("Content-Length"))
	}

	response = serve(handler, http.MethodHead, "/stream", "", "")
	if response.Code != http.StatusOK || response.Body.Len() != 0 || produced {
		t.Fatalf("HEAD stream: code=%d body=%q produced=%v", response.Code, response.Body.String(), produced)
	}

	response = serve(handler, http.MethodGet, "/no-content", "", "")
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("204 write: code=%d body=%q", response.Code, response.Body.String())
	}
	if !errors.Is(writeErr, http.ErrBodyNotAllowed) {
		t.Fatalf("204 write error: %v", writeErr)
	}
}

type trackingRenderer struct {
	calls int
}

func (r *trackingRenderer) Render(_ context.Context, w io.Writer, _ string, _ any) error {
	r.calls++
	_, err := io.WriteString(w, "rendered")

	return err
}

type trackingReader struct {
	reader io.Reader
	reads  int
}

func (r *trackingReader) Read(p []byte) (int, error) {
	r.reads++
	return r.reader.Read(p)
}

func TestResponseHeadSkipsDeferredProducers(t *testing.T) {
	renderer := &trackingRenderer{}
	reader := &trackingReader{reader: strings.NewReader("streamed")}

	mux := newMux(rest.Options{Views: renderer})
	mux.Get("/render", func(c *rest.Context) error { return c.Render("page", nil) })
	mux.Get("/stream", func(c *rest.Context) error { return c.Stream(reader, "text/plain") })
	handler := serveStandard(t, mux)

	for _, path := range []string{"/render", "/stream"} {
		response := serve(handler, http.MethodHead, path, "", "")
		if response.Code != http.StatusOK || response.Body.Len() != 0 {
			t.Fatalf("HEAD %s: code=%d body=%q", path, response.Code, response.Body.String())
		}
	}
	if renderer.calls != 0 || reader.reads != 0 {
		t.Fatalf("HEAD ran producers: renderer=%d reads=%d", renderer.calls, reader.reads)
	}

	if response := serve(handler, http.MethodGet, "/render", "", ""); response.Code != http.StatusOK || response.Body.String() != "rendered" {
		t.Fatalf("GET render: code=%d body=%q", response.Code, response.Body.String())
	}
	if response := serve(handler, http.MethodGet, "/stream", "", ""); response.Code != http.StatusOK || response.Body.String() != "streamed" {
		t.Fatalf("GET stream: code=%d body=%q", response.Code, response.Body.String())
	}
	if renderer.calls != 1 || reader.reads == 0 {
		t.Fatalf("GET skipped producers: renderer=%d reads=%d", renderer.calls, reader.reads)
	}
}

func TestEncodingErrorsReachHandlerBeforeCommit(t *testing.T) {
	mux := newMux()
	mux.Get("/encode", func(c *rest.Context) error {
		c.Status(http.StatusNoContent)
		if c.JSON(make(chan int)) == nil || c.XML(make(chan int)) == nil {
			t.Error("invalid input must return an encoding error")
		}
		if c.Committed() {
			t.Error("encoding committed the response")
		}

		return c.Status(http.StatusOK).Text("recovered")
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/encode", "", "")
	if response.Code != http.StatusOK || response.Body.String() != "recovered" {
		t.Fatalf("response = %d %q", response.Code, response.Body.String())
	}
}
