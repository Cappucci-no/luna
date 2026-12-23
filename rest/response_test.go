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
		c.OnResponse(func(r *rest.Context) {
			calls++
			r.Header().Set("X-Final", "yes")
		})

		return c.Text("ok")
	})
	handler := mux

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
		c.OnResponse(func(*rest.Context) {
			calls++
			panic("finalizer failed")
		})

		return c.Text("ok")
	})
	handler := mux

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
		c.OnResponse(func(*rest.Context) { panic("finalizer failed") })

		return errors.New("boom")
	})
	handler := mux

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` || handled != 1 {
		t.Fatalf("error handler: code=%d handled=%d body=%q", response.Code, handled, response.Body.String())
	}
}

func TestResponseRejectsEngineOwnedFraming(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		c.Header().Set("Transfer-Encoding", "chunked")

		return c.Text("ok")
	})
	handler := mux

	response := serve(handler, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("framing validation: code=%d body=%q", response.Code, response.Body.String())
	}
}

func TestResponseValidatesFinalizerFraming(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		c.OnResponse(func(r *rest.Context) {
			r.Header().Set("Transfer-Encoding", "chunked")
		})

		return c.Text("ok")
	})
	handler := mux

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

		flushErr = http.NewResponseController(c).Flush()

		return nil
	})

	response := serve(mux, http.MethodGet, "/", "", "")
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
		h := c.Header()
		if got := h.Get("Location"); got != "/old" {
			t.Fatalf("pending location = %q", got)
		}
		h.Del("Location")
		if c.Header().Get("Location") != "" {
			t.Fatal("deleted location restored on header access")
		}
		return nil
	})
	res := serve(mux, "GET", "/", "", "").Result()
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "" {
		t.Fatalf("redirect: %d %v", res.StatusCode, res.Header)
	}
}

func TestResponseFlushErrorDuringStream(t *testing.T) {
	var flushErr error
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		return c.StreamFunc(func(r *rest.Context) error {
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
		c.Header().Set("X-User", "base")
		http.SetCookie(c, &http.Cookie{Name: "base", Value: "0"})
		if err := next(c); err != nil {
			return err
		}
		h := c.Header()
		if h.Get("X-User") != "second" || h.Get("Content-Type") != "application/json" {
			t.Fatalf("pending headers: %v", h)
		}
		if len(w.Header()) != 0 {
			t.Fatalf("headers published before commit: %v", w.Header())
		}
		h.Set("X-User", "middleware")
		h.Del("Content-Type")
		c.OnResponse(func(r *rest.Context) {
			if r.Header().Get("X-User") != "middleware" {
				t.Fatal("finalizer did not see middleware changes")
			}
			r.Header().Set("X-User", "final")
		})
		return nil
	})
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	h := w.Result().Header
	if h.Get("X-User") != "final" || h.Get("Content-Type") != "" {
		t.Fatalf("committed headers: %v", h)
	}
	if got := h.Values("Set-Cookie"); !slices.Equal(got, []string{"base=0", "a=1", "b=2"}) {
		t.Fatalf("cookies: %v", got)
	}
}

func TestReplyHeadersPreserveUserHeadersAndRetractDefaults(t *testing.T) {
	for _, mode := range []string{"replace", "invalid", "panic"} {
		t.Run(mode, func(t *testing.T) {
			mux := newMux()
			mux.Get("/", func(c *rest.Context) error {
				return c.Text("secret").Header("X-Secret", "private").Cookie(&http.Cookie{Name: "session", Value: "secret"})
			}).Middleware(func(c *rest.Context, next rest.Handler) error {
				c.Header().Set("X-Base", "original")
				if err := next(c); err != nil {
					return err
				}
				c.Header()["X-Base"][0] = "modified"
				switch mode {
				case "replace":
					return c.NoContent().Header("X-New", "yes")
				case "invalid":
					c.Header().Set("Content-Length", "invalid")
				case "panic":
					c.OnResponse(func(*rest.Context) { panic("failed") })
				}
				return nil
			})
			res := serve(mux, "GET", "/", "", "").Result()
			want := http.StatusInternalServerError
			if mode == "replace" {
				want = http.StatusNoContent
				if res.Header.Get("X-New") != "yes" {
					t.Fatal("missing replacement header")
				}
				if res.Header.Get("Content-Type") != "" {
					t.Fatalf("replaced text default survived: %v", res.Header)
				}
			} else if res.Header.Get("Content-Type") != "application/json" {
				t.Fatalf("error default content type: %v", res.Header)
			}
			if res.StatusCode != want || res.Header.Get("X-Base") != "modified" ||
				res.Header.Get("X-Secret") != "private" || res.Header.Get("Set-Cookie") != "session=secret" {
				t.Fatalf("response: %d %v", res.StatusCode, res.Header)
			}
		})
	}
}

func TestStreamFlushRunsProducerOnce(t *testing.T) {
	calls := 0
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		return c.StreamFunc(func(r *rest.Context) error {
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
	rendered := 0
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		return c.StreamFunc(func(*rest.Context) error {
			calls++
			return cause
		}).Header("X-Stream", "yes")
	}}
	k.Errors.Render = func(c *rest.Context, err error) error {
		rendered++
		return c.Text("retry").Status(503)
	}
	res := serve(k, "GET", "/", "", "")
	if calls != 1 || rendered != 0 || res.Code != http.StatusInternalServerError ||
		res.Body.String() != `{"message":"Internal Server Error"}` || res.Result().Header.Get("X-Stream") != "yes" {
		t.Fatalf("calls=%d rendered=%d status=%d body=%q headers=%v", calls, rendered, res.Code, res.Body.String(), res.Result().Header)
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
				func(c *rest.Context) error { c.WriteHeader(tc.code); return nil },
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
		c.OnResponse(func(*rest.Context) { calls++ })
		c.WriteHeader(http.StatusCreated)
		c.WriteHeader(0)
		c.WriteHeader(http.StatusAccepted)
		if n, err := c.Write(nil); n != 0 || err != nil {
			t.Fatalf("empty write: %d, %v", n, err)
		}
		_, err := c.WriteString("ok")
		return err
	}}
	res := serve(k, "GET", "/", "", "")
	if calls != 1 || res.Code != http.StatusCreated || res.Body.String() != "ok" {
		t.Fatalf("calls=%d status=%d body=%q", calls, res.Code, res.Body.String())
	}
}

func TestContextHeaderMapIsStableAcrossResponseLifecycle(t *testing.T) {
	var pending http.Header
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		pending = c.Header()
		pending.Set("X-Pre", "yes")
		return c.JSON("ok")
	}).Middleware(func(c *rest.Context, next rest.Handler) error {
		if err := next(c); err != nil {
			return err
		}

		if pending.Get("Content-Type") != "application/json" {
			t.Fatalf("declaration wrote to a different header map: %v", pending)
		}
		if pending.Get("X-Pre") != "yes" {
			t.Fatal("pre-declaration header disappeared")
		}
		pending.Set("X-Post", "yes")
		return nil
	})

	res := serve(mux, "GET", "/", "", "")
	h := res.Result().Header
	if res.Code != http.StatusOK || h.Get("X-Pre") != "yes" || h.Get("X-Post") != "yes" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("status=%d headers=%v body=%q", res.Code, h, res.Body.String())
	}
}

func TestHeaderChangesAfterCommitStayOffTheWire(t *testing.T) {
	var committed http.Header
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		committed = c.Header()
		committed.Set("X-Before", "yes")
		c.WriteHeader(http.StatusAccepted)
		committed.Set("X-After", "no")
		if c.Header().Get("X-After") != "no" {
			t.Fatal("committed header map was replaced")
		}
		return nil
	}}

	res := serve(k, "GET", "/", "", "")
	h := res.Result().Header
	if res.Code != http.StatusAccepted || h.Get("X-Before") != "yes" || h.Get("X-After") != "" {
		t.Fatalf("status=%d headers=%v", res.Code, h)
	}
}

func TestResponseHeaderSequence(t *testing.T) {
	tests := []struct {
		name        string
		handle      rest.Handler
		wantStatus  int
		wantType    string
		wantBody    string
		wantHeaders map[string]string
	}{
		{
			name: "explicit header before declaration wins",
			handle: func(c *rest.Context) error {
				c.Header().Set("Content-Type", "application/vnd.test+json")
				c.Header().Set("Location", "/custom")
				return c.JSON("ok")
			},
			wantStatus: http.StatusOK,
			wantType:   "application/vnd.test+json",
			wantBody:   `"ok"`,
			wantHeaders: map[string]string{
				"Location": "/custom",
			},
		},
		{
			name: "deletion before declaration is a no-op for later default",
			handle: func(c *rest.Context) error {
				c.Header().Del("Content-Type")
				return c.JSON("ok")
			},
			wantStatus: http.StatusOK,
			wantType:   "application/json",
			wantBody:   `"ok"`,
		},
		{
			name: "empty explicit header suppresses declaration default",
			handle: func(c *rest.Context) error {
				c.Header().Set("Content-Type", "")
				return c.JSON("ok")
			},
			wantStatus: http.StatusOK,
			wantType:   "",
			wantBody:   `"ok"`,
		},
		{
			name: "declaration then WithoutHeader removes default",
			handle: func(c *rest.Context) error {
				return c.JSON("ok").WithoutHeader("Content-Type")
			},
			wantStatus: http.StatusOK,
			wantType:   "",
			wantBody:   `"ok"`,
		},
		{
			name: "declaration then explicit override",
			handle: func(c *rest.Context) error {
				return c.Text("ok").Header("Content-Type", "text/custom")
			},
			wantStatus: http.StatusOK,
			wantType:   "text/custom",
			wantBody:   "ok",
		},
		{
			name: "delete then later declaration applies its default",
			handle: func(c *rest.Context) error {
				_ = c.JSON("old").WithoutHeader("Content-Type")
				return c.Text("new")
			},
			wantStatus: http.StatusOK,
			wantType:   "text/plain; charset=utf-8",
			wantBody:   "new",
		},
		{
			name: "WithoutHeader accepts multiple keys",
			handle: func(c *rest.Context) error {
				c.Header().Set("X-Temp", "yes")
				return c.JSON("ok").WithoutHeader("Content-Type", "X-Temp")
			},
			wantStatus: http.StatusOK,
			wantType:   "",
			wantBody:   `"ok"`,
			wantHeaders: map[string]string{
				"X-Temp": "",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := serve(&rest.Kernel{Handler: tc.handle}, "GET", "/", "", "")
			h := res.Result().Header
			if res.Code != tc.wantStatus || res.Body.String() != tc.wantBody || h.Get("Content-Type") != tc.wantType {
				t.Fatalf("status=%d type=%q body=%q", res.Code, h.Get("Content-Type"), res.Body.String())
			}
			for key, want := range tc.wantHeaders {
				if got := h.Get(key); got != want {
					t.Fatalf("%s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

func TestResponseReplacementRetractsDefaultsAndPreservesUserHeaders(t *testing.T) {
	replace := func(handle rest.Handler, replacement func(*rest.Context) error) *testHarness {
		mux := newMux()
		mux.Get("/", handle).Middleware(func(c *rest.Context, next rest.Handler) error {
			if err := next(c); err != nil {
				return err
			}
			return replacement(c)
		})
		return mux
	}

	t.Run("old default retracted and new default applied", func(t *testing.T) {
		res := serve(replace(func(c *rest.Context) error { return c.JSON("old") }, func(c *rest.Context) error { return c.Text("new") }), "GET", "/", "", "")
		if res.Code != http.StatusOK || res.Body.String() != "new" || res.Result().Header.Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatalf("status=%d type=%q body=%q", res.Code, res.Result().Header.Get("Content-Type"), res.Body.String())
		}
	})

	t.Run("direct override survives replacement", func(t *testing.T) {
		res := serve(replace(func(c *rest.Context) error { return c.JSON("old") }, func(c *rest.Context) error {
			c.Header().Set("Content-Type", "application/custom")
			return c.Text("new")
		}), "GET", "/", "", "")
		if res.Result().Header.Get("Content-Type") != "application/custom" || res.Body.String() != "new" {
			t.Fatalf("type=%q body=%q", res.Result().Header.Get("Content-Type"), res.Body.String())
		}
	})

	t.Run("explicit reply header with the default value stays user-owned", func(t *testing.T) {
		res := serve(replace(func(c *rest.Context) error {
			return c.Text("old").Header("Content-Type", "text/plain; charset=utf-8")
		}, func(c *rest.Context) error { return c.JSON("new") }), "GET", "/", "", "")
		if res.Result().Header.Get("Content-Type") != "text/plain; charset=utf-8" || res.Body.String() != `"new"` {
			t.Fatalf("type=%q body=%q", res.Result().Header.Get("Content-Type"), res.Body.String())
		}
	})

	t.Run("redirect default retracted with its default status", func(t *testing.T) {
		res := serve(replace(func(c *rest.Context) error { return c.Redirect("/old") }, func(c *rest.Context) error { return c.Text("done") }), "GET", "/", "", "")
		if res.Code != http.StatusOK || res.Result().Header.Get("Location") != "" || res.Body.String() != "done" {
			t.Fatalf("status=%d location=%q body=%q", res.Code, res.Result().Header.Get("Location"), res.Body.String())
		}
	})

	t.Run("user Location survives replacement", func(t *testing.T) {
		res := serve(replace(func(c *rest.Context) error { return c.Redirect("/old") }, func(c *rest.Context) error {
			c.Header().Set("Location", "/custom")
			return c.Text("done")
		}), "GET", "/", "", "")
		if res.Code != http.StatusOK || res.Result().Header.Get("Location") != "/custom" {
			t.Fatalf("status=%d location=%q", res.Code, res.Result().Header.Get("Location"))
		}
	})
}

func TestResponseExplicitStatusPrecedence(t *testing.T) {
	t.Run("Status before JSON declaration", func(t *testing.T) {
		res := serve(&rest.Kernel{Handler: func(c *rest.Context) error {
			c.Status(http.StatusCreated)
			return c.JSON("ok")
		}}, "GET", "/", "", "")
		if res.Code != http.StatusCreated || res.Result().Header.Get("Content-Type") != "application/json" || res.Body.String() != `"ok"` {
			t.Fatalf("status=%d type=%q body=%q", res.Code, res.Result().Header.Get("Content-Type"), res.Body.String())
		}
	})

	t.Run("Status before redirect declaration", func(t *testing.T) {
		res := serve(&rest.Kernel{Handler: func(c *rest.Context) error {
			c.Status(http.StatusTemporaryRedirect)
			return c.Redirect("/next")
		}}, "GET", "/", "", "")
		if res.Code != http.StatusTemporaryRedirect || res.Result().Header.Get("Location") != "/next" {
			t.Fatalf("status=%d location=%q", res.Code, res.Result().Header.Get("Location"))
		}
	})

	t.Run("later declaration overrides explicit status", func(t *testing.T) {
		mux := newMux()
		mux.Get("/", func(c *rest.Context) error {
			c.Status(http.StatusCreated)
			return c.Text("old")
		}).Middleware(func(c *rest.Context, next rest.Handler) error {
			if err := next(c); err != nil {
				return err
			}
			return c.NoContent()
		})
		res := serve(mux, "GET", "/", "", "")
		if res.Code != http.StatusNoContent || res.Result().Header.Get("Content-Type") != "" || res.Body.String() != "" {
			t.Fatalf("status=%d type=%q body=%q", res.Code, res.Result().Header.Get("Content-Type"), res.Body.String())
		}
	})

	t.Run("reply status does not carry into replacement", func(t *testing.T) {
		mux := newMux()
		mux.Get("/", func(c *rest.Context) error {
			return c.JSON("old").Status(http.StatusCreated)
		}).Middleware(func(c *rest.Context, next rest.Handler) error {
			if err := next(c); err != nil {
				return err
			}
			return c.Text("new")
		})
		res := serve(mux, "GET", "/", "", "")
		if res.Code != http.StatusOK || res.Body.String() != "new" {
			t.Fatalf("status=%d body=%q", res.Code, res.Body.String())
		}
	})

	t.Run("error clears explicit status", func(t *testing.T) {
		quietLogs(t)
		res := serve(&rest.Kernel{Handler: func(c *rest.Context) error {
			c.Status(http.StatusCreated)
			return errors.New("boom")
		}}, "GET", "/", "", "")
		if res.Code != http.StatusInternalServerError || res.Body.String() != `{"message":"Internal Server Error"}` {
			t.Fatalf("status=%d body=%q", res.Code, res.Body.String())
		}
	})
}

func TestErrorResponseRetractsReplyDefaultsAndPreservesUserHeaders(t *testing.T) {
	quietLogs(t)

	t.Run("reply default replaced by error default", func(t *testing.T) {
		res := serve(&rest.Kernel{Handler: func(c *rest.Context) error {
			c.Text("secret").Header("X-Explicit", "yes")
			c.Header().Set("X-Keep", "yes")
			return errors.New("boom")
		}}, "GET", "/", "", "")
		h := res.Result().Header
		if res.Code != http.StatusInternalServerError || h.Get("Content-Type") != "application/json" ||
			h.Get("X-Explicit") != "yes" || h.Get("X-Keep") != "yes" || res.Body.String() != `{"message":"Internal Server Error"}` {
			t.Fatalf("status=%d headers=%v body=%q", res.Code, h, res.Body.String())
		}
	})

	t.Run("custom Content-Type survives error rendering", func(t *testing.T) {
		res := serve(&rest.Kernel{Handler: func(c *rest.Context) error {
			c.Header().Set("Content-Type", "application/problem+json")
			c.Text("ignored")
			return errors.New("boom")
		}}, "GET", "/", "", "")
		h := res.Result().Header
		if res.Code != http.StatusInternalServerError || h.Get("Content-Type") != "application/problem+json" {
			t.Fatalf("status=%d headers=%v", res.Code, h)
		}
	})
}
