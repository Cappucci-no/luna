package rest_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDispatchMatchesServeMux(t *testing.T) {
	standard := http.NewServeMux()
	stdHandle := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Handler", name)
			if id := r.PathValue("id"); id != "" {
				w.Header().Set("X-User", id)
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
	handle := func(name string) rest.Handler {
		return func(c *rest.Context) error {
			c.Header().Set("X-Handler", name)
			if id := c.Req.Param("id"); id != "" {
				c.Header().Set("X-User", id)
			}
			return c.NoContent()
		}
	}

	standard.HandleFunc("GET /users/{id}", stdHandle("user"))
	standard.HandleFunc("GET /users", stdHandle("users"))
	standard.HandleFunc("POST /users", stdHandle("create"))
	standard.HandleFunc("PUT /users", stdHandle("replace"))
	standard.HandleFunc("GET /files/", stdHandle("files"))
	standard.HandleFunc("GET example.com/host", stdHandle("host"))
	standard.HandleFunc("HEAD /head-only", stdHandle("head"))

	app := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Get("/users/{id}", handle("user"))
		r.Get("/users", handle("users"))
		r.Post("/users", handle("create"))
		r.Put("/users", handle("replace"))
		r.Get("/files/", handle("files"))
		r.Host("example.com").Get("/host", handle("host"))
		r.Head("/head-only", handle("head"))
	}})

	tests := []struct {
		name         string
		method       string
		target       string
		wantStatus   int
		wantAllow    string
		wantLocation string
		wantHandler  string
		wantUser     string
	}{
		{"exact route", http.MethodGet, "/users", http.StatusNoContent, "", "", "users", ""},
		{"wildcard parameter", http.MethodGet, "/users/42", http.StatusNoContent, "", "", "user", "42"},
		{"escaped slash in parameter", http.MethodGet, "/users/a%2Fb", http.StatusNoContent, "", "", "user", "a/b"},
		{"encoded parameter", http.MethodGet, "/users/%31", http.StatusNoContent, "", "", "user", "1"},
		{"encoded dot parameter", http.MethodGet, "/users/%2e", http.StatusNoContent, "", "", "user", "."},
		{"encoded literal segment", http.MethodGet, "/%75sers", http.StatusNoContent, "", "", "users", ""},
		{"query ignored by matching", http.MethodGet, "/users?q=1", http.StatusNoContent, "", "", "users", ""},
		{"post route", http.MethodPost, "/users", http.StatusNoContent, "", "", "create", ""},
		{"put route", http.MethodPut, "/users", http.StatusNoContent, "", "", "replace", ""},
		{"path cleaned with query", http.MethodGet, "/users//42?active=1", http.StatusTemporaryRedirect, "", "/users/42?active=1", "", ""},
		{"dot segments cleaned", http.MethodGet, "/users/../users/42?x=1", http.StatusTemporaryRedirect, "", "/users/42?x=1", "", ""},
		{"missing path still cleaned", http.MethodGet, "/missing//path", http.StatusTemporaryRedirect, "", "/missing/path", "", ""},
		{"post path cleaned", http.MethodPost, "/users//42?q=1", http.StatusTemporaryRedirect, "", "/users/42?q=1", "", ""},
		{"head path cleaned", http.MethodHead, "/users//42", http.StatusTemporaryRedirect, "", "/users/42", "", ""},
		{"subtree root redirect", http.MethodGet, "/files", http.StatusTemporaryRedirect, "", "/files/", "", ""},
		{"subtree route", http.MethodGet, "/files/a/b", http.StatusNoContent, "", "", "files", ""},
		{"subtree path cleaned", http.MethodGet, "/files//a", http.StatusTemporaryRedirect, "", "/files/a", "", ""},
		{"subtree mismatch", http.MethodPost, "/files", http.StatusMethodNotAllowed, "GET, HEAD", "", "", ""},
		{"method mismatch", http.MethodDelete, "/users", http.StatusMethodNotAllowed, "GET, HEAD, POST, PUT", "", "", ""},
		{"implicit options mismatch", http.MethodOptions, "/users", http.StatusMethodNotAllowed, "GET, HEAD, POST, PUT", "", "", ""},
		{"wildcard method mismatch", http.MethodPost, "/users/42", http.StatusMethodNotAllowed, "GET, HEAD", "", "", ""},
		{"head falls back to get", http.MethodHead, "/users", http.StatusNoContent, "", "", "users", ""},
		{"explicit head route", http.MethodHead, "/head-only", http.StatusNoContent, "", "", "head", ""},
		{"get does not fall back to head", http.MethodGet, "/head-only", http.StatusMethodNotAllowed, "HEAD", "", "", ""},
		{"missing route", http.MethodGet, "/missing", http.StatusNotFound, "", "", "", ""},
		{"trailing slash mismatch", http.MethodGet, "/users/42/", http.StatusNotFound, "", "", "", ""},
		{"escaped slash alone misses", http.MethodGet, "/users/%2F", http.StatusNotFound, "", "", "", ""},
		{"connect skips path cleaning", http.MethodConnect, "/users//42", http.StatusNotFound, "", "", "", ""},
		{"host route", http.MethodGet, "http://example.com/host", http.StatusNoContent, "", "", "host", ""},
		{"host route ignores port", http.MethodGet, "http://example.com:8080/host", http.StatusNoContent, "", "", "host", ""},
		{"host route misses other host", http.MethodGet, "http://other.example.com/host", http.StatusNotFound, "", "", "", ""},
		{"host keeps path routes", http.MethodGet, "http://example.com/users/42", http.StatusNoContent, "", "", "user", "42"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			want := httptest.NewRecorder()
			standard.ServeHTTP(want, httptest.NewRequest(test.method, test.target, nil))

			got := httptest.NewRecorder()
			app.ServeHTTP(got, httptest.NewRequest(test.method, test.target, nil))

			assert.Equal(t, test.wantStatus, got.Code)
			assert.Equal(t, test.wantAllow, got.Header().Get("Allow"))
			assert.Equal(t, test.wantLocation, got.Header().Get("Location"))
			assert.Equal(t, test.wantHandler, got.Header().Get("X-Handler"))
			assert.Equal(t, test.wantUser, got.Header().Get("X-User"))

			assert.Equal(t, want.Code, got.Code, "status differs from ServeMux")
			for _, key := range []string{"Allow", "Location", "X-Handler", "X-User"} {
				assert.Equal(t, want.Header().Get(key), got.Header().Get(key), key)
			}
		})
	}
}

func TestStandardMissesUseStandardSemantics(t *testing.T) {
	handle := func(c *rest.Context) error { return c.NoContent() }
	app := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Get("/users", handle)
		r.Post("/users", handle)
		r.Put("/users", handle)
		r.Get("/users/{id}", handle)
		r.Head("/head-only", handle)
	}})

	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantBody   string
		wantAllow  string
	}{
		{"missing route", http.MethodGet, "/missing", http.StatusNotFound, `{"message":"Not Found"}`, ""},
		{"nested missing route", http.MethodGet, "/users/42/extra", http.StatusNotFound, `{"message":"Not Found"}`, ""},
		{"trailing slash mismatch", http.MethodGet, "/users/42/", http.StatusNotFound, `{"message":"Not Found"}`, ""},
		{"method mismatch", http.MethodDelete, "/users", http.StatusMethodNotAllowed, `{"message":"Method Not Allowed"}`, "GET, HEAD, POST, PUT"},
		{"implicit options mismatch", http.MethodOptions, "/users", http.StatusMethodNotAllowed, `{"message":"Method Not Allowed"}`, "GET, HEAD, POST, PUT"},
		{"wildcard method mismatch", http.MethodPost, "/users/42", http.StatusMethodNotAllowed, `{"message":"Method Not Allowed"}`, "GET, HEAD"},
		{"head-only route rejects get", http.MethodGet, "/head-only", http.StatusMethodNotAllowed, `{"message":"Method Not Allowed"}`, "HEAD"},
		{"asterisk-form request", http.MethodOptions, "*", http.StatusBadRequest, `{"message":"Bad Request"}`, ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, test.target, nil)
			resp := pass(t, app, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantAllow, resp.Header().Get("Allow"))
			assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		})
	}
}

func TestDispatchMissSkipsRouteMiddleware(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantAllow  string
	}{
		{"not found", http.MethodGet, "/missing", http.StatusNotFound, ""},
		{"method mismatch", http.MethodPost, "/users", http.StatusMethodNotAllowed, "GET, HEAD"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handlerCalls := 0
			middlewareCalls := 0
			app := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/users", func(c *rest.Context) error {
					handlerCalls++
					return c.NoContent()
				}).Middleware(func(c *rest.Context, next rest.Handler) error {
					middlewareCalls++
					return next(c)
				})
			}})

			resp := serve(app, test.method, test.target, "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantAllow, resp.Header().Get("Allow"))
			assert.Zero(t, handlerCalls)
			assert.Zero(t, middlewareCalls)
		})
	}
}

func TestDispatchAgainFromMiddleware(t *testing.T) {
	tests := []struct {
		name     string
		method   string
		target   string
		retry    func(*http.Request)
		wantBody string
	}{
		{
			name:     "not found then match",
			method:   http.MethodGet,
			target:   "/missing",
			retry:    func(req *http.Request) { req.URL.Path = "/users" },
			wantBody: "call-1",
		},
		{
			name:     "method mismatch then match",
			method:   http.MethodPost,
			target:   "/users",
			retry:    func(req *http.Request) { req.Method = http.MethodGet },
			wantBody: "call-1",
		},
		{
			name:   "redirect then match",
			method: http.MethodGet,
			target: "/users//",
			retry: func(req *http.Request) {
				req.URL.Path = "/users"
				req.URL.RawPath = ""
			},
			wantBody: "call-1",
		},
		{
			name:     "matched route then match",
			method:   http.MethodGet,
			target:   "/users",
			retry:    func(*http.Request) {},
			wantBody: "call-2",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var req *http.Request
			calls := 0
			app := newEngine(testOptions{
				Middleware: func(chain *[]rest.Middleware) {
					*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
						_ = next(c)
						test.retry(req)
						return next(c)
					})
				},
				Routes: func(r *rest.Router) {
					r.Get("/users", func(c *rest.Context) error {
						calls++
						return c.Text(fmt.Sprintf("call-%d", calls))
					})
				},
			})
			req = httptest.NewRequest(test.method, test.target, nil)

			resp := pass(t, app, req)
			require.Equal(t, http.StatusOK, resp.Code)
			require.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, "text/plain; charset=utf-8", resp.Header().Get("Content-Type"))
			assert.Empty(t, resp.Header().Get("Allow"))
			assert.Empty(t, resp.Header().Get("Location"))
		})
	}
}
