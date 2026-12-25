package rest_test

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRouterRequiresConstructor(t *testing.T) {
	var r rest.Router
	handler, err := r.Handler()
	assert.Nil(t, handler)
	assert.EqualError(t, err, "rest: router is uninitialized")

	handle := func(c *rest.Context) error { return c.NoContent() }
	tests := []struct {
		name     string
		register func()
	}{
		{"get", func() { r.Get("/", handle) }},
		{"method", func() { r.Method(http.MethodGet, "/", handle) }},
		{"any", func() { r.Any("/", handle) }},
		{"handle", func() {
			r.Handle("GET /", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		}},
		{"handlefunc", func() { r.HandleFunc("GET /", func(http.ResponseWriter, *http.Request) {}) }},
		{"group", func() {
			r.Group(func(group *rest.Router) { group.Get("/", handle) })
		}},
		{"derived scope", func() {
			r.Prefix("/api").Host("example.com").Name("api.").Middleware().Get("/", handle)
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requirePanic(t, test.register)
		})
	}
}

func TestRouterRegistrationMethods(t *testing.T) {
	notAllowed := `{"message":"Method Not Allowed"}`
	tests := []struct {
		name       string
		register   func(*rest.Router, string, rest.Handler) *rest.Route
		method     string
		wantStatus int
		wantAllow  string
		wantMethod string
		wantBody   string
	}{
		{"get", (*rest.Router).Get, http.MethodGet, http.StatusOK, "", "GET", "ok"},
		{"get handles head", (*rest.Router).Get, http.MethodHead, http.StatusOK, "", "HEAD", ""},
		{"get rejects post", (*rest.Router).Get, http.MethodPost, http.StatusMethodNotAllowed, "GET, HEAD", "", notAllowed},
		{"post", (*rest.Router).Post, http.MethodPost, http.StatusOK, "", "POST", "ok"},
		{"put", (*rest.Router).Put, http.MethodPut, http.StatusOK, "", "PUT", "ok"},
		{"patch", (*rest.Router).Patch, http.MethodPatch, http.StatusOK, "", "PATCH", "ok"},
		{"delete", (*rest.Router).Delete, http.MethodDelete, http.StatusOK, "", "DELETE", "ok"},
		{"head", (*rest.Router).Head, http.MethodHead, http.StatusOK, "", "HEAD", ""},
		{"head rejects get", (*rest.Router).Head, http.MethodGet, http.StatusMethodNotAllowed, "HEAD", "", notAllowed},
		{"options", (*rest.Router).Options, http.MethodOptions, http.StatusOK, "", "OPTIONS", "ok"},
		{"connect", (*rest.Router).Connect, http.MethodConnect, http.StatusOK, "", "CONNECT", "ok"},
		{"trace", (*rest.Router).Trace, http.MethodTrace, http.StatusOK, "", "TRACE", "ok"},
		{"any custom method", (*rest.Router).Any, "CUSTOM", http.StatusOK, "", "CUSTOM", "ok"},
		{
			name: "method trims and uppercases",
			register: func(r *rest.Router, path string, h rest.Handler) *rest.Route {
				return r.Method(" get ", path, h)
			},
			method:     http.MethodGet,
			wantStatus: http.StatusOK,
			wantMethod: "GET",
			wantBody:   "ok",
		},
		{
			name: "method trims mixed whitespace",
			register: func(r *rest.Router, path string, h rest.Handler) *rest.Route {
				return r.Method("\tpost\n", path, h)
			},
			method:     http.MethodPost,
			wantStatus: http.StatusOK,
			wantMethod: "POST",
			wantBody:   "ok",
		},
		{
			name: "method blank registers any",
			register: func(r *rest.Router, path string, h rest.Handler) *rest.Route {
				return r.Method("   ", path, h)
			},
			method:     http.MethodDelete,
			wantStatus: http.StatusOK,
			wantMethod: "DELETE",
			wantBody:   "ok",
		},
		{
			name: "method custom normalized",
			register: func(r *rest.Router, path string, h rest.Handler) *rest.Route {
				return r.Method(" custom ", path, h)
			},
			method:     "CUSTOM",
			wantStatus: http.StatusOK,
			wantMethod: "CUSTOM",
			wantBody:   "ok",
		},
		{
			name: "request method stays case sensitive",
			register: func(r *rest.Router, path string, h rest.Handler) *rest.Route {
				return r.Method("get", path, h)
			},
			method:     "get",
			wantStatus: http.StatusMethodNotAllowed,
			wantAllow:  "GET, HEAD",
			wantBody:   notAllowed,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := rest.New()
			route := test.register(app.Router, "/resource", func(c *rest.Context) error {
				c.Header().Set("X-Method", c.Req.Method())
				return c.Text("ok")
			})
			require.NotNil(t, route)

			resp := serve(app, test.method, "/resource", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantAllow, resp.Header().Get("Allow"))
			assert.Equal(t, test.wantMethod, resp.Header().Get("X-Method"))
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}

func TestRouterScopePrefix(t *testing.T) {
	tests := []struct {
		name      string
		prefixes  []string
		path      string
		target    string
		wantRoute string
	}{
		{"root without prefix", nil, "", "/", "/"},
		{"relative path gets leading slash", nil, "users", "/users", "/users"},
		{"absolute path under prefix", []string{"/api/"}, "/users", "/api/users", "/api/users"},
		{"relative path under prefix", []string{"/api"}, "users", "/api/users", "/api/users"},
		{"chained prefixes append", []string{"/api/", "/v1/"}, "/users", "/api/v1/users", "/api/v1/users"},
		{"trailing slash path preserved", []string{"/api"}, "/", "/api/", "/api/"},
		{"empty path keeps trimmed prefix", []string{"/api//"}, "", "/api", "/api"},
		{"root prefix is empty", []string{"/"}, "/users", "/users", "/users"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := rest.New()
			r := app.Router
			for _, prefix := range test.prefixes {
				r = r.Prefix(prefix)
			}
			r.Get(test.path, func(c *rest.Context) error { return c.Text(c.Route()) })

			resp := serve(app, http.MethodGet, test.target, "", "")
			assert.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, test.wantRoute, resp.Body.String())
		})
	}
}

func TestRouterScopesAreIndependent(t *testing.T) {
	app := rest.New()
	trace := func(name string) rest.Middleware {
		return func(c *rest.Context, next rest.Handler) error {
			c.Header().Set("X-Trace", c.Header().Get("X-Trace")+name+">")
			err := next(c)
			c.Header().Set("X-Trace", c.Header().Get("X-Trace")+"<"+name)
			return err
		}
	}
	handle := func(c *rest.Context) error {
		c.Header().Set("X-Route", c.Route())
		return c.Text(c.Req.Host())
	}

	base := app.Router
	scoped := base.Prefix("/api").Name("api.").Middleware(trace("api"))
	scoped.Get("/users", handle).Name("users").Middleware(trace("route"))
	scoped.Get("/plain", handle).Name("plain")

	child := scoped.Middleware(trace("child"))
	child.Get("/child", handle).Name("child")

	chain := []rest.Middleware{trace("saved")}
	snapshotted := base.Middleware(chain...)
	chain[0] = trace("mutated")
	snapshotted.Get("/snapshot", handle).Name("snapshot")

	_ = base.Middleware(trace("unused"))
	base.Get("/root", handle)
	base.Host("base.example.com").Get("/dashboard", handle)
	base.Host("base.example.com").Host("alt.example.com").Get("/dashboard", handle)

	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantBody   string
		wantRoute  string
		wantTrace  string
	}{
		{"root has no scoped middleware", http.MethodGet, "/root", http.StatusOK, "example.com", "/root", ""},
		{"scoped route", http.MethodGet, "/api/users", http.StatusOK, "example.com", "/api/users", "api>route><route<api"},
		{"route middleware isolated", http.MethodGet, "/api/plain", http.StatusOK, "example.com", "/api/plain", "api><api"},
		{"child adds middleware", http.MethodGet, "/api/child", http.StatusOK, "example.com", "/api/child", "api>child><child<api"},
		{"parent unaffected by prefix", http.MethodGet, "/users", http.StatusNotFound, `{"message":"Not Found"}`, "", ""},
		{"discarded scope registers nothing", http.MethodGet, "/unused", http.StatusNotFound, `{"message":"Not Found"}`, "", ""},
		{"middleware slice snapshotted", http.MethodGet, "/snapshot", http.StatusOK, "example.com", "/snapshot", "saved><saved"},
		{"base host route", http.MethodGet, "http://base.example.com/dashboard", http.StatusOK, "base.example.com", "/dashboard", ""},
		{"derived host replaces base", http.MethodGet, "http://alt.example.com/dashboard", http.StatusOK, "alt.example.com", "/dashboard", ""},
		{"host match ignores port", http.MethodGet, "http://base.example.com:8080/dashboard", http.StatusOK, "base.example.com:8080", "/dashboard", ""},
		{"host route misses other host", http.MethodGet, "http://other.example.com/dashboard", http.StatusNotFound, `{"message":"Not Found"}`, "", ""},
		{"default host misses host route", http.MethodGet, "/dashboard", http.StatusNotFound, `{"message":"Not Found"}`, "", ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp := serve(app, test.method, test.target, "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantRoute, resp.Header().Get("X-Route"))
			assert.Equal(t, test.wantTrace, resp.Header().Get("X-Trace"))
		})
	}
}

func TestRouterBodyLimitScope(t *testing.T) {
	echo := func(c *rest.Context) error {
		body, err := io.ReadAll(c.Req.Body())
		if err != nil {
			return err
		}
		return c.Text(string(body))
	}
	app := newEngine(testOptions{Routes: func(r *rest.Router) {
		r.Prefix("/limited").Middleware(middleware.BodyLimit(4)).Post("/", echo)
		r.Post("/open", echo)
	}})

	tests := []struct {
		name       string
		target     string
		body       string
		wantStatus int
		wantBody   string
	}{
		{"at scoped limit", "/limited/", "1234", http.StatusOK, "1234"},
		{"exceeds scoped limit", "/limited/", "12345", http.StatusRequestEntityTooLarge, `{"message":"Request Entity Too Large"}`},
		{"outside scope has no limit", "/open", "123456", http.StatusOK, "123456"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp := serve(app, http.MethodPost, test.target, "text/plain", test.body)
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}

func TestRouterHandleAndHandleFunc(t *testing.T) {
	tests := []struct {
		name       string
		prefix     string
		pattern    string
		method     string
		target     string
		handleFunc bool
		write      bool
		wantStatus int
		wantAllow  string
		wantSource string
		wantID     string
		wantBody   string
	}{
		{"handle writes through context", "", "GET /resource/{id}", http.MethodGet, "/resource/42", false, true, http.StatusCreated, "", "stdlib", "42", "created"},
		{"handle methodless pattern accepts post", "", "/events", http.MethodPost, "/events", false, true, http.StatusAccepted, "", "stdlib", "", "accepted"},
		{"handle normalizes lowercase method", "", "post /submit", http.MethodPost, "/submit", false, true, http.StatusCreated, "", "stdlib", "", "created"},
		{"handle uses scoped prefix", "/api", "GET /health", http.MethodGet, "/api/health", false, true, http.StatusOK, "", "stdlib", "", "ok"},
		{"handle rejects other methods", "", "GET /health", http.MethodPost, "/health", false, true, http.StatusMethodNotAllowed, "GET, HEAD", "", "", `{"message":"Method Not Allowed"}`},
		{"handlefunc writes through context", "", "DELETE /items/{id}", http.MethodDelete, "/items/7", true, true, http.StatusAccepted, "", "stdlib", "7", "removed"},
		{"handlefunc commits implicit 200", "", "DELETE /items/{id}", http.MethodDelete, "/items/7", true, false, http.StatusOK, "", "stdlib", "7", ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			std := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Source", "stdlib")
				if id := r.PathValue("id"); id != "" {
					w.Header().Set("X-ID", id)
				}
				if !test.write {
					return
				}
				w.WriteHeader(test.wantStatus)
				_, _ = w.Write([]byte(test.wantBody))
			})

			app := rest.New()
			r := app.Router
			if test.prefix != "" {
				r = r.Prefix(test.prefix)
			}
			var route *rest.Route
			if test.handleFunc {
				route = r.HandleFunc(test.pattern, std)
			} else {
				route = r.Handle(test.pattern, std)
			}
			require.NotNil(t, route)

			resp := serve(app, test.method, test.target, "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantAllow, resp.Header().Get("Allow"))
			assert.Equal(t, test.wantSource, resp.Header().Get("X-Source"))
			assert.Equal(t, test.wantID, resp.Header().Get("X-ID"))
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}

func TestRouteNameConflicts(t *testing.T) {
	handle := func(c *rest.Context) error { return c.NoContent() }
	tests := []struct {
		name    string
		setup   func(*rest.Router)
		wantErr string
	}{
		{
			name: "duplicate names",
			setup: func(r *rest.Router) {
				r.Get("/one", handle).Name("same")
				r.Get("/two", handle).Name("same")
			},
			wantErr: `duplicate route name "same" on GET /one and GET /two`,
		},
		{
			name: "names span methods",
			setup: func(r *rest.Router) {
				r.Get("/one", handle).Name("same")
				r.Post("/one", handle).Name("same")
			},
			wantErr: `duplicate route name "same" on GET /one and POST /one`,
		},
		{
			name: "names span hosts",
			setup: func(r *rest.Router) {
				r.Host("a.example.com").Get("/one", handle).Name("same")
				r.Host("b.example.com").Get("/one", handle).Name("same")
			},
			wantErr: `duplicate route name "same" on GET a.example.com/one and GET b.example.com/one`,
		},
		{
			name: "scope prefix applies to name",
			setup: func(r *rest.Router) {
				r.Name("api.").Get("/one", handle).Name("same")
				r.Get("/two", handle).Name("api.same")
			},
			wantErr: `duplicate route name "api.same" on GET /one and GET /two`,
		},
		{
			name: "empty names are ignored",
			setup: func(r *rest.Router) {
				r.Get("/one", handle)
				r.Get("/two", handle).Name("")
				r.Get("/three", handle)
			},
		},
		{
			name: "empty suffix keeps non-empty prefix",
			setup: func(r *rest.Router) {
				r.Name("api.").Get("/one", handle).Name("")
				r.Name("api.").Get("/two", handle).Name("")
			},
			wantErr: `duplicate route name "api." on GET /one and GET /two`,
		},
		{
			name: "names are case sensitive",
			setup: func(r *rest.Router) {
				r.Get("/one", handle).Name("same")
				r.Get("/two", handle).Name("Same")
			},
		},
		{
			name: "last name assignment wins",
			setup: func(r *rest.Router) {
				r.Get("/one", handle).Name("first").Name("second")
				r.Get("/two", handle).Name("first")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := rest.New()
			test.setup(app.Router)

			handler, err := app.Router.Handler()
			if test.wantErr == "" {
				require.NoError(t, err)
				assert.NotNil(t, handler)
				return
			}

			assert.Nil(t, handler)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "rest: route compilation failed")
			assert.Contains(t, err.Error(), test.wantErr)
		})
	}
}

func TestRouterCompilationFailures(t *testing.T) {
	handle := func(c *rest.Context) error { return c.NoContent() }
	noop := func(c *rest.Context, next rest.Handler) error { return next(c) }
	tests := []struct {
		name    string
		setup   func(*rest.Router)
		wantErr []string
	}{
		{
			name:    "nil handler",
			setup:   func(r *rest.Router) { r.Get("/nil", nil) },
			wantErr: []string{"route GET /nil has no handler"},
		},
		{
			name:    "nil route middleware",
			setup:   func(r *rest.Router) { r.Get("/guarded", handle).Middleware(noop, nil) },
			wantErr: []string{"route GET /guarded middleware: middleware 1 is nil"},
		},
		{
			name:    "nil scoped middleware",
			setup:   func(r *rest.Router) { r.Prefix("/api").Middleware(nil).Get("/users", handle) },
			wantErr: []string{"route GET /api/users middleware: middleware 0 is nil"},
		},
		{
			name:    "invalid pattern",
			setup:   func(r *rest.Router) { r.Get("/users/{id", handle) },
			wantErr: []string{`route "GET /users/{id":`},
		},
		{
			name: "conflicting pattern",
			setup: func(r *rest.Router) {
				r.Get("/users/{id}", handle)
				r.Get("/users/{name}", handle)
			},
			wantErr: []string{`route "GET /users/{name}":`},
		},
		{
			name: "multiple problems are joined",
			setup: func(r *rest.Router) {
				r.Get("/one", nil).Name("same")
				r.Get("/two", nil).Name("same")
				r.Get("/three", handle).Middleware(nil)
			},
			wantErr: []string{
				`duplicate route name "same" on GET /one and GET /two`,
				"route GET /one has no handler",
				"route GET /two has no handler",
				"route GET /three middleware: middleware 0 is nil",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := rest.NewRouter()
			test.setup(r)

			handler, err := r.Handler()
			assert.Nil(t, handler)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "rest: route compilation failed")
			for _, want := range test.wantErr {
				assert.Contains(t, err.Error(), want)
			}

			require.NotPanics(t, func() { r.Get("/still-open", handle) })
			handler, err = r.Handler()
			assert.Nil(t, handler)
			assert.Error(t, err)
		})
	}
}

func TestRouterCompileFailureCanRetry(t *testing.T) {
	app := rest.New()
	handle := func(c *rest.Context) error { return c.NoContent() }
	app.Get("/one", handle).Name("same")
	second := app.Get("/two", handle).Name("same")

	_, err := app.Router.Handler()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "rest: route compilation failed")
	assert.Contains(t, err.Error(), `duplicate route name "same" on GET /one and GET /two`)

	third := app.Get("/three", handle).Name("three")
	second.Name("two")

	handler, err := app.Router.Handler()
	require.NoError(t, err)
	require.NotNil(t, handler)

	again, err := app.Router.Handler()
	require.NoError(t, err)
	require.NotNil(t, again)

	for _, path := range []string{"/one", "/two", "/three"} {
		resp := serve(app, http.MethodGet, path, "", "")
		assert.Equal(t, http.StatusNoContent, resp.Code, path)
	}
	requirePanic(t, func() { third.Name("late") })
	requirePanic(t, func() { app.Get("/late", handle) })
}

func TestRouterFreezesAfterCompilation(t *testing.T) {
	handle := func(c *rest.Context) error { return c.NoContent() }
	noop := func(c *rest.Context, next rest.Handler) error { return next(c) }
	tests := []struct {
		name   string
		mutate func(*rest.Router, *rest.Route)
	}{
		{"route name", func(_ *rest.Router, route *rest.Route) { route.Name("late") }},
		{"route middleware", func(_ *rest.Router, route *rest.Route) { route.Middleware(noop) }},
		{"method", func(r *rest.Router, _ *rest.Route) { r.Method(http.MethodGet, "/late", handle) }},
		{"get", func(r *rest.Router, _ *rest.Route) { r.Get("/late", handle) }},
		{"post", func(r *rest.Router, _ *rest.Route) { r.Post("/late", handle) }},
		{"put", func(r *rest.Router, _ *rest.Route) { r.Put("/late", handle) }},
		{"patch", func(r *rest.Router, _ *rest.Route) { r.Patch("/late", handle) }},
		{"delete", func(r *rest.Router, _ *rest.Route) { r.Delete("/late", handle) }},
		{"head", func(r *rest.Router, _ *rest.Route) { r.Head("/late", handle) }},
		{"options", func(r *rest.Router, _ *rest.Route) { r.Options("/late", handle) }},
		{"connect", func(r *rest.Router, _ *rest.Route) { r.Connect("/late", handle) }},
		{"trace", func(r *rest.Router, _ *rest.Route) { r.Trace("/late", handle) }},
		{"any", func(r *rest.Router, _ *rest.Route) { r.Any("/late", handle) }},
		{"handle", func(r *rest.Router, _ *rest.Route) {
			r.Handle("GET /late", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		}},
		{"handlefunc", func(r *rest.Router, _ *rest.Route) {
			r.HandleFunc("GET /late", func(http.ResponseWriter, *http.Request) {})
		}},
		{"derived scope", func(r *rest.Router, _ *rest.Route) {
			r.Prefix("/api").Host("example.com").Name("api.").Middleware(noop).Get("/late", handle)
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := rest.NewRouter()
			route := r.Get("/", handle)
			_, err := r.Handler()
			require.NoError(t, err)

			requirePanic(t, func() { test.mutate(r, route) })
		})
	}
}

func TestRouterDerivedScopesAfterFreeze(t *testing.T) {
	handle := func(c *rest.Context) error { return c.NoContent() }
	noop := func(c *rest.Context, next rest.Handler) error { return next(c) }
	r := rest.NewRouter()
	r.Get("/", handle)
	_, err := r.Handler()
	require.NoError(t, err)

	var api *rest.Router
	require.NotPanics(t, func() {
		api = r.Prefix("/api").Host("example.com").Name("api.").Middleware(noop)
	})
	require.NotNil(t, api)

	require.NotPanics(t, func() {
		api.Group(func(group *rest.Router) {
			_ = group.Prefix("/v2").Host("other.example.com").Name("v2.").Middleware()
		})
	})

	handler, err := api.Handler()
	require.NoError(t, err)
	require.NotNil(t, handler)

	requirePanic(t, func() {
		api.Group(func(group *rest.Router) {
			group.Get("/late", handle)
		})
	})
	requirePanic(t, func() {
		api.Handle("GET /late", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	})
}

func TestRouterConcurrentDerivation(t *testing.T) {
	handle := func(c *rest.Context) error { return c.NoContent() }

	t.Run("concurrent handler compilation", func(t *testing.T) {
		r := rest.NewRouter()
		r.Get("/health", handle)

		errs := make(chan error, 8)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				_, err := r.Prefix("/api").Name("api.").Handler()
				errs <- err
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			require.NoError(t, err)
		}
		requirePanic(t, func() { r.Get("/late", handle) })
	})

	t.Run("concurrent derived registration", func(t *testing.T) {
		app := rest.New()
		const count = 16
		var wg sync.WaitGroup
		for i := range count {
			wg.Go(func() {
				scope := app.Router.Prefix(fmt.Sprintf("/tenant-%d", i)).Name(fmt.Sprintf("tenant%d.", i))
				scope.Get("/items", handle)
			})
		}
		wg.Wait()

		handler, err := app.Router.Handler()
		require.NoError(t, err)
		require.NotNil(t, handler)

		for i := range count {
			path := fmt.Sprintf("/tenant-%d/items", i)
			resp := serve(app, http.MethodGet, path, "", "")
			assert.Equal(t, http.StatusNoContent, resp.Code, path)
		}
		resp := serve(app, http.MethodGet, "/items", "", "")
		assert.Equal(t, http.StatusNotFound, resp.Code)
	})
}
