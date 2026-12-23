package rest_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestResponseOnResponseRunsOnce(t *testing.T) {
	mux := newMux()
	var calls int
	mux.Get("/", func(c *rest.Context) error {
		c.Resp.OnResponse(func(r *rest.Response) {
			calls++
			r.Header().Set("X-Final", "yes")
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
		c.Resp.OnResponse(func(*rest.Response) {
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

			return c.Text("handled").Status(http.StatusInternalServerError)
		}
	}})
	mux.Get("/", func(c *rest.Context) error {
		c.Resp.OnResponse(func(*rest.Response) { panic("finalizer failed") })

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
		c.Resp.Header().Set("Transfer-Encoding", "chunked")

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
		c.Resp.OnResponse(func(r *rest.Response) {
			r.Header().Set("Transfer-Encoding", "chunked")
		})

		return c.Text("ok")
	})
	handler := serveStandard(t, mux)

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("finalizer framing validation: code=%d body=%q", response.Code, response.Body.String())
	}
}

func TestResponseControllerFlushesPendingResponse(t *testing.T) {
	var flushErr error
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		return c.Text("ok")
	}).Middleware(func(c *rest.Context, next rest.Handler) error {
		if err := next(c); err != nil {
			return err
		}

		flushErr = http.NewResponseController(&c.Resp).Flush()

		return nil
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/", "", "")
	if flushErr != nil || response.Code != http.StatusOK || response.Body.String() != "ok" {
		t.Fatalf("flush: err=%v code=%d body=%q", flushErr, response.Code, response.Body.String())
	}
}

func TestResponseHeaderExposesPendingMetadata(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		return c.Redirect("/old")
	}).Middleware(func(c *rest.Context, next rest.Handler) error {
		if err := next(c); err != nil {
			return err
		}
		h := c.Resp.Header()
		if got := h.Get("Location"); got != "/old" {
			t.Fatalf("pending location = %q", got)
		}
		h.Del("Location")
		if c.Resp.Header().Get("Location") != "" {
			t.Fatal("deleted location restored on header access")
		}
		return nil
	})
	res := serve(serveStandard(t, mux), "GET", "/", "", "").Result()
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "" {
		t.Fatalf("redirect: %d %v", res.StatusCode, res.Header)
	}
}

func TestResponseFlushErrorDuringStream(t *testing.T) {
	var flushErr error
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		return c.StreamFunc(func(r *rest.Response) error {
			flushErr = http.NewResponseController(r).Flush()
			_, err := r.WriteString("data")
			return err
		})
	}}
	w := httptest.NewRecorder()
	k.ServeHTTP(struct{ http.ResponseWriter }{w}, httptest.NewRequest("GET", "/", nil))
	if !errors.Is(flushErr, http.ErrNotSupported) || w.Body.String() != "data" {
		t.Fatalf("flush: err=%v body=%q", flushErr, w.Body.String())
	}
}

func TestReplyHeadersCommit(t *testing.T) {
	w := httptest.NewRecorder()
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		return c.JSON("ok").
			Header("X-User", "first").
			Header("x-user", "second").
			Cookie(&http.Cookie{Name: "a", Value: "1"}).
			Cookie(&http.Cookie{Name: "b", Value: "2"})
	}).Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Resp.Header().Set("X-User", "base")
		http.SetCookie(&c.Resp, &http.Cookie{Name: "base", Value: "0"})
		if err := next(c); err != nil {
			return err
		}
		h := c.Resp.Header()
		if h.Get("X-User") != "second" || h.Get("Content-Type") != "application/json" {
			t.Fatalf("pending headers: %v", h)
		}
		if w.Header().Get("X-User") != "base" || len(w.Header().Values("Set-Cookie")) != 1 {
			t.Fatalf("headers published before commit: %v", w.Header())
		}
		h.Set("X-User", "middleware")
		h.Del("Content-Type")
		c.Resp.OnResponse(func(r *rest.Response) {
			if r.Header().Get("X-User") != "middleware" {
				t.Fatal("finalizer did not see middleware changes")
			}
			r.Header().Set("X-User", "final")
		})
		return nil
	})
	serveStandard(t, mux).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	h := w.Result().Header
	if h.Get("X-User") != "final" || h.Get("Content-Type") != "" {
		t.Fatalf("committed headers: %v", h)
	}
	if got := h.Values("Set-Cookie"); !slices.Equal(got, []string{"base=0", "a=1", "b=2"}) {
		t.Fatalf("cookies: %v", got)
	}
}

func TestReplyHeadersDiscarded(t *testing.T) {
	for _, mode := range []string{"replace", "invalid", "panic"} {
		t.Run(mode, func(t *testing.T) {
			mux := newMux()
			mux.Get("/", func(c *rest.Context) error {
				return c.Text("secret").Header("X-Secret", "private").Cookie(&http.Cookie{Name: "session", Value: "secret"})
			}).Middleware(func(c *rest.Context, next rest.Handler) error {
				c.Resp.Header().Set("X-Base", "original")
				if err := next(c); err != nil {
					return err
				}
				c.Resp.Header()["X-Base"][0] = "modified"
				switch mode {
				case "replace":
					return c.NoContent().Header("X-New", "yes")
				case "invalid":
					c.Resp.Header().Set("Content-Length", "invalid")
				case "panic":
					c.Resp.OnResponse(func(*rest.Response) { panic("failed") })
				}
				return nil
			})
			res := serve(serveStandard(t, mux), "GET", "/", "", "").Result()
			want := http.StatusInternalServerError
			if mode == "replace" {
				want = http.StatusNoContent
				if res.Header.Get("X-New") != "yes" {
					t.Fatal("missing replacement header")
				}
			}
			if res.StatusCode != want || res.Header.Get("X-Base") != "original" || res.Header.Get("X-Secret") != "" || res.Header.Get("Set-Cookie") != "" {
				t.Fatalf("response: %d %v", res.StatusCode, res.Header)
			}
		})
	}
}

func TestStreamFlushRunsProducerOnce(t *testing.T) {
	calls := 0
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		return c.StreamFunc(func(r *rest.Response) error {
			calls++
			if calls != 1 {
				t.Fatal("recursive stream producer")
			}
			for range 2 {
				if err := r.FlushError(); err != nil {
					return err
				}
			}
			_, err := r.WriteString("event")
			return err
		}).Status(202)
	}}
	res := serve(k, "GET", "/", "", "")
	if calls != 1 || !res.Flushed || res.Code != 202 || res.Body.String() != "event" {
		t.Fatalf("calls=%d flushed=%t status=%d body=%q", calls, res.Flushed, res.Code, res.Body.String())
	}
}

func TestStreamFailureBeforeCommit(t *testing.T) {
	cause := errors.New("stream unavailable")
	calls := 0
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		return c.StreamFunc(func(*rest.Response) error {
			calls++
			return cause
		}).Header("X-Stream", "yes")
	}}
	k.Errors.Render = func(c *rest.Context, err error) error {
		if err != cause || c.Resp.Committed() {
			t.Fatalf("unexpected stream error %v committed=%t", err, c.Resp.Committed())
		}
		return c.Text("retry").Status(503)
	}
	res := serve(k, "GET", "/", "", "")
	if calls != 1 || res.Code != 503 || res.Body.String() != "retry" || res.Result().Header.Get("X-Stream") != "" {
		t.Fatalf("calls=%d status=%d body=%q headers=%v", calls, res.Code, res.Body.String(), res.Result().Header)
	}
}

func TestResponseStatusBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		want int
	}{
		{"informational", 199, 500},
		{"minimum", 200, 200},
		{"maximum", 599, 599},
		{"out of range", 600, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, handler := range []rest.Handler{
				func(c *rest.Context) error { return c.Text("ok").Status(tc.code) },
				func(c *rest.Context) error { c.Resp.WriteHeader(tc.code); return nil },
			} {
				res := serve(&rest.Kernel{Handler: handler}, "GET", "/", "", "")
				if res.Code != tc.want {
					t.Fatalf("status %d: got %d, want %d", tc.code, res.Code, tc.want)
				}
			}
		})
	}
}

func TestResponseFirstCommitWins(t *testing.T) {
	calls := 0
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		c.Resp.OnResponse(func(*rest.Response) { calls++ })
		c.Resp.WriteHeader(http.StatusCreated)
		c.Resp.WriteHeader(0)
		c.Resp.WriteHeader(http.StatusAccepted)
		if n, err := c.Resp.Write(nil); n != 0 || err != nil {
			t.Fatalf("empty write: %d, %v", n, err)
		}
		_, err := c.Resp.WriteString("ok")
		return err
	}}
	res := serve(k, "GET", "/", "", "")
	if calls != 1 || res.Code != http.StatusCreated || res.Body.String() != "ok" {
		t.Fatalf("calls=%d status=%d body=%q", calls, res.Code, res.Body.String())
	}
}
