package rest_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
)

func TestRequestSetContextReplacesContext(t *testing.T) {
	type contextKey struct{}

	tests := []struct {
		name      string
		path      string
		want      string
		wantPanic bool
		setup     func(*rest.Engine, *string)
	}{
		{
			name: "handler replaces context",
			path: "/attached",
			want: "attached",
			setup: func(app *rest.Engine, got *string) {
				app.Get("/attached", func(c *rest.Context) error {
					c.Req.SetContext(context.WithValue(c.Req.Context(), contextKey{}, "attached"))
					*got, _ = c.Req.Context().Value(contextKey{}).(string)
					return c.NoContent()
				})
			},
		},
		{
			name: "middleware replacement reaches wrapped handler",
			path: "/wrapped",
			want: "wrapped",
			setup: func(app *rest.Engine, got *string) {
				app.Get("/wrapped", rest.WrapHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					*got, _ = r.Context().Value(contextKey{}).(string)
					w.WriteHeader(http.StatusNoContent)
				}))).Middleware(func(c *rest.Context, next rest.Handler) error {
					c.Req.SetContext(context.WithValue(c.Req.Context(), contextKey{}, "wrapped"))
					return next(c)
				})
			},
		},
		{
			name:      "nil context panics",
			path:      "/nil",
			wantPanic: true,
			setup: func(app *rest.Engine, _ *string) {
				app.Get("/nil", func(c *rest.Context) error {
					c.Req.SetContext(nil)
					return c.NoContent()
				})
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got string
			app := newEngine()
			test.setup(app, &got)

			if test.wantPanic {
				requirePanic(t, func() {
					_ = serve(app, http.MethodGet, test.path, "", "")
				})
				return
			}

			resp := serve(app, http.MethodGet, test.path, "", "")
			require.Equal(t, http.StatusNoContent, resp.Code)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestRequestAccessors(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		method  string
		target  string
		body    string
		prepare func(*http.Request)
		handle  rest.Handler
		want    string
	}{
		{
			name:    "method",
			pattern: "/users/{id}",
			method:  http.MethodPatch,
			target:  "/users/7",
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Method()) },
			want:    http.MethodPatch,
		},
		{
			name:    "path",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/7?verbose=1",
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Path()) },
			want:    "/users/7",
		},
		{
			name:    "host",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/7",
			prepare: func(req *http.Request) { req.Host = "api.example.com:8443" },
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Host()) },
			want:    "api.example.com:8443",
		},
		{
			name:    "http scheme",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/7",
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Scheme()) },
			want:    "http",
		},
		{
			name:    "https scheme",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/7",
			prepare: func(req *http.Request) { req.TLS = &tls.ConnectionState{} },
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Scheme()) },
			want:    "https",
		},
		{
			name:    "path parameter",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/42",
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Param("id")) },
			want:    "42",
		},
		{
			name:    "missing path parameter",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/42",
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Param("missing")) },
			want:    "",
		},
		{
			name:    "first header value",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/7",
			prepare: func(req *http.Request) {
				req.Header.Add("X-Tag", "first")
				req.Header.Add("X-Tag", "second")
			},
			handle: func(c *rest.Context) error { return c.Text(c.Req.Header("X-Tag")) },
			want:   "first",
		},
		{
			name:    "all header values",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/7",
			prepare: func(req *http.Request) {
				req.Header.Add("X-Tag", "first")
				req.Header.Add("X-Tag", "second")
			},
			handle: func(c *rest.Context) error {
				return c.Text(strings.Join(c.Req.HeaderValues("X-Tag"), ","))
			},
			want: "first,second",
		},
		{
			name:    "missing header",
			pattern: "/users/{id}",
			method:  http.MethodGet,
			target:  "/users/7",
			handle:  func(c *rest.Context) error { return c.Text(c.Req.Header("X-Missing")) },
			want:    "",
		},
		{
			name:    "request body",
			pattern: "/users/{id}",
			method:  http.MethodPost,
			target:  "/users/7",
			body:    `{"name":"luna"}`,
			handle: func(c *rest.Context) error {
				body, err := io.ReadAll(c.Req.Body())
				if err != nil {
					return err
				}
				return c.Text(string(body))
			},
			want: `{"name":"luna"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Any(test.pattern, test.handle)
			}})
			var body io.Reader
			if test.body != "" {
				body = strings.NewReader(test.body)
			}
			req := httptest.NewRequest(test.method, test.target, body)
			if test.prepare != nil {
				test.prepare(req)
			}

			resp := pass(t, engine, req)
			require.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, test.want, resp.Body.String())
		})
	}
}

func TestRequestQuery(t *testing.T) {
	tests := []struct {
		name       string
		target     string
		handle     rest.Handler
		wantStatus int
		wantBody   string
	}{
		{
			name:   "query values preserve repeated keys",
			target: "/users?tag=go&tag=rest&page=2",
			handle: func(c *rest.Context) error {
				values, err := c.Req.QueryValues()
				if err != nil {
					return err
				}
				return c.JSON(struct {
					Tags []string `json:"tags"`
					Page string   `json:"page"`
				}{
					Tags: values["tag"],
					Page: values.Get("page"),
				})
			},
			wantStatus: http.StatusOK,
			wantBody:   `{"tags":["go","rest"],"page":"2"}`,
		},
		{
			name:       "query returns decoded first value",
			target:     "/users?tag=hello+world&tag=second",
			handle:     func(c *rest.Context) error { return c.Text(c.Req.Query("tag")) },
			wantStatus: http.StatusOK,
			wantBody:   "hello world",
		},
		{
			name:       "query returns empty for missing key",
			target:     "/users?tag=go",
			handle:     func(c *rest.Context) error { return c.Text(c.Req.Query("missing")) },
			wantStatus: http.StatusOK,
			wantBody:   "",
		},
		{
			name:   "query values reject malformed query",
			target: "/users?tag=%zz",
			handle: func(c *rest.Context) error {
				_, err := c.Req.QueryValues()
				return err
			},
			wantStatus: http.StatusBadRequest,
			wantBody:   `{"message":"Bad Request"}`,
		},
		{
			name:       "query returns empty for malformed query",
			target:     "/users?tag=%zz",
			handle:     func(c *rest.Context) error { return c.Text("[" + c.Req.Query("tag") + "]") },
			wantStatus: http.StatusOK,
			wantBody:   "[]",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/users", test.handle)
			}})

			resp := serve(engine, http.MethodGet, test.target, "", "")
			require.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}

func TestRequestCookie(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "present cookie", value: "abc", want: "abc"},
		{name: "missing cookie", value: "", want: "missing"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					cookie, err := c.Req.Cookie("session")
					if err != nil {
						if errors.Is(err, http.ErrNoCookie) {
							return c.Text("missing")
						}
						return err
					}
					return c.Text(cookie.Value)
				})
			}})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if test.value != "" {
				req.AddCookie(&http.Cookie{Name: "session", Value: test.value})
			}
			resp := pass(t, engine, req)
			require.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, test.want, resp.Body.String())
		})
	}
}

func TestRequestLimitBody(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		body       string
		limit      int64
		wantStatus int
		wantBody   string
	}{
		{
			name:       "body below limit",
			method:     http.MethodPost,
			body:       "abc",
			limit:      5,
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
		{
			name:       "body at limit",
			method:     http.MethodPost,
			body:       "abc",
			limit:      3,
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
		{
			name:       "body over limit",
			method:     http.MethodPost,
			body:       "abcd",
			limit:      3,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name:       "empty body",
			method:     http.MethodGet,
			limit:      0,
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Any("/", func(c *rest.Context) error {
					c.Req.LimitBody(test.limit)
					_, err := io.ReadAll(c.Req.Body())
					if err != nil {
						return err
					}
					return c.Text("ok")
				})
			}})

			var body io.Reader
			if test.body != "" {
				body = strings.NewReader(test.body)
			}
			req := httptest.NewRequest(test.method, "/", body)
			resp := pass(t, engine, req)
			require.Equal(t, test.wantStatus, resp.Code)
			if test.wantBody != "" {
				assert.Equal(t, test.wantBody, resp.Body.String())
			}
		})
	}
}
