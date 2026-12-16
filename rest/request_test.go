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

// TestRequestSetContextReplacesContext checks the seam middleware uses to attach
// request-scoped values, and that ignoring a nil context keeps the handler's.
func TestRequestSetContextReplacesContext(t *testing.T) {
	quietLogs(t)

	mux := newMux()

	type key struct{}

	values := make(map[string]string)
	var engineContext context.Context

	mux.Get("/", func(c *rest.Context) error {
		engineContext = c.Req.Context()
		if value, ok := engineContext.Value(key{}).(string); ok {
			values["derived"] = value
		}
		c.Req.SetContext(nil)
		if c.Req.Context() != engineContext {
			values["nil"] = "changed"
		}

		return c.NoContent()
	})

	mux.Get("/attached", func(c *rest.Context) error {
		c.Req.SetContext(context.WithValue(c.Req.Context(), key{}, "attached"))
		values["attached"], _ = c.Req.Context().Value(key{}).(string)

		return c.NoContent()
	})

	handler := serveStandard(t, mux)

	if response := serve(handler, http.MethodGet, "/", "", ""); response.Code != http.StatusNoContent {
		t.Fatalf("status: %d", response.Code)
	}
	if response := serve(handler, http.MethodGet, "/attached", "", ""); response.Code != http.StatusNoContent {
		t.Fatalf("status: %d", response.Code)
	}

	if values["nil"] != "" {
		t.Error("SetContext(nil) replaced the handler context")
	}
	if values["attached"] != "attached" {
		t.Errorf("attached value: %q", values["attached"])
	}
}

// deadlineRecorder records the read deadlines the request pipeline arms, so a test
// can tell whether a request paid for one.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (r *deadlineRecorder) SetReadDeadline(deadline time.Time) error {
	r.deadlines = append(r.deadlines, deadline)

	return nil
}

// TestBodyTimeoutArmsOnFirstBodyRead checks that Config.BodyTimeout costs nothing
// for a request that never reads its body, and that an armed deadline is cleared
// before the connection carries the next request.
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

// TestDisabledBodyTimeoutArmsNothing checks that a zero BodyTimeout leaves the
// connection's own deadlines alone even when the handler reads the body.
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
