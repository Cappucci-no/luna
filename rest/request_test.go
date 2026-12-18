package rest_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

func TestRequestSetContextReplacesContext(t *testing.T) {
	quietLogs(t)

	mux := newMux()

	type key struct{}
	values := make(map[string]string)

	mux.Get("/attached", func(c *rest.Context) error {
		c.Req.SetContext(context.WithValue(c.Req.Context(), key{}, "attached"))
		values["handler"], _ = c.Req.Context().Value(key{}).(string)

		return c.NoContent()
	})

	mux.Get("/wrapped", rest.WrapHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values["wrapped"], _ = r.Context().Value(key{}).(string)
		w.WriteHeader(http.StatusNoContent)
	}))).Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Req.SetContext(context.WithValue(c.Req.Context(), key{}, "wrapped"))
		return next(c)
	})

	handler := serveStandard(t, mux)

	if response := serve(handler, http.MethodGet, "/attached", "", ""); response.Code != http.StatusNoContent {
		t.Fatalf("status: %d", response.Code)
	}
	if response := serve(handler, http.MethodGet, "/wrapped", "", ""); response.Code != http.StatusNoContent {
		t.Fatalf("status: %d", response.Code)
	}

	if values["handler"] != "attached" {
		t.Errorf("handler value: %q", values["handler"])
	}
	if values["wrapped"] != "wrapped" {
		t.Errorf("wrapped handler value: %q", values["wrapped"])
	}
}

func TestClientIPUsesTrustedProxies(t *testing.T) {
	for _, test := range []struct {
		name    string
		proxies []string
		remote  string
		forward string
		want    string
	}{
		{"untrusted peer", nil, "198.51.100.8:4321", "203.0.113.9", "198.51.100.8"},
		{"trusted peer", []string{"198.51.100.8/32"}, "198.51.100.8:4321", "203.0.113.9", "203.0.113.9"},
		{"trusted chain", []string{"198.51.100.8/32", "203.0.113.0/24"}, "198.51.100.8:4321", "192.0.2.7, 203.0.113.9", "192.0.2.7"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux(rest.Options{Proxies: test.proxies})
			mux.Get("/", func(c *rest.Context) error { return c.Text(c.Req.ClientIP()) })

			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr = test.remote
			if test.forward != "" {
				request.Header.Set("X-Forwarded-For", test.forward)
			}
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)

			if response.Code != http.StatusOK || response.Body.String() != test.want {
				t.Fatalf("response: %d %q, want %q", response.Code, response.Body.String(), test.want)
			}
		})
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (r *deadlineRecorder) SetReadDeadline(deadline time.Time) error {
	r.deadlines = append(r.deadlines, deadline)

	return nil
}

func TestBodyTimeoutArmsOnFirstBodyRead(t *testing.T) {
	quietLogs(t)

	mux := newMux(rest.Options{
		Config: func(c *rest.Config) { c.BodyTimeout = time.Minute },
		Routes: func(r *rest.Router) {
			r.Get("/idle", func(c *rest.Context) error { return c.Text("ok") })
			r.Post("/read", func(c *rest.Context) error {
				_, err := io.Copy(io.Discard, c.Req.Body())
				return err
			})
			r.Post("/json", func(c *rest.Context) error {
				var body struct {
					Name string `json:"name"`
				}
				if err := c.Req.BindJSONInto(&body); err != nil {
					return err
				}
				return c.JSON(body)
			})
		},
	})

	cases := []struct {
		name  string
		route string
		body  string
		want  int
	}{
		{"body untouched", "/idle", "", 0},
		{"body read", "/read", "x", 2},
		{"json bind", "/json", `{"name":"luna"}`, 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, tc.route, strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			recorder := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}

			mux.ServeHTTP(recorder, request)

			if len(recorder.deadlines) != tc.want {
				t.Fatalf("deadlines = %d, want %d", len(recorder.deadlines), tc.want)
			}
			if tc.want > 0 {
				if recorder.deadlines[0].IsZero() {
					t.Fatal("the deadline must be set before the body is read")
				}
				if !recorder.deadlines[len(recorder.deadlines)-1].IsZero() {
					t.Fatal("the deadline must be cleared after the request")
				}
			}
		})
	}
}

func TestDisabledBodyTimeoutArmsNothing(t *testing.T) {
	quietLogs(t)

	mux := newMux(rest.Options{
		Config: func(c *rest.Config) { c.BodyTimeout = 0 },
		Routes: func(r *rest.Router) {
			r.Post("/read", func(c *rest.Context) error {
				_, err := io.Copy(io.Discard, c.Req.Body())
				return err
			})
		},
	})

	request := httptest.NewRequest(http.MethodPost, "/read", strings.NewReader("x"))
	recorder := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}

	mux.ServeHTTP(recorder, request)

	if len(recorder.deadlines) != 0 {
		t.Fatalf("deadlines = %d, want none", len(recorder.deadlines))
	}
}
