package rest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

func quietLogs(t *testing.T) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

func captureLogs(t *testing.T, buffer *bytes.Buffer) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buffer, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

type testHarness struct {
	*rest.Router

	config     rest.Config
	errors     rest.Errors
	global     rest.Chain
	proxies    []string
	files      fs.FS
	views      rest.Views
	once       sync.Once
	kernel     *rest.Kernel
	compileErr error
}

func newMux(options ...rest.Options) *testHarness {
	opts := rest.Options{}
	if len(options) != 0 {
		opts = options[0]
	}

	config := rest.DefaultConfig()
	if opts.Config != nil {
		opts.Config(&config)
	}
	var configuredErrors rest.Errors
	if opts.Errors != nil {
		opts.Errors(&configuredErrors)
	}
	var global rest.Chain
	if opts.Middleware != nil {
		opts.Middleware(&global)
	}

	router := rest.NewRouter()
	if opts.Routes != nil {
		opts.Routes(router)
	}

	return &testHarness{
		Router:  router,
		config:  config,
		errors:  configuredErrors,
		global:  global,
		proxies: opts.Proxies,
		files:   opts.Files,
		views:   opts.Views,
	}
}

func (m *testHarness) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	m.once.Do(func() {
		handler, err := m.Router.Handler()
		proxies, proxyErr := rest.ParseProxies(m.proxies...)
		if err != nil || proxyErr != nil {
			m.compileErr = errors.Join(err, proxyErr)
			return
		}
		m.kernel = &rest.Kernel{
			Config:  &m.config,
			Handler: handler.Through(m.global...),
			Errors:  m.errors,
			Proxies: proxies,
			Files:   m.files,
			Views:   m.views,
		}
	})
	if m.compileErr != nil {
		http.Error(w, m.compileErr.Error(), http.StatusInternalServerError)
		return
	}
	m.kernel.ServeHTTP(w, request)
}

func serveStandard(t *testing.T, mux *testHarness) *testHarness {
	t.Helper()

	return mux
}

func serve(mux http.Handler, method, target, contentType, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	return response
}

func pass(t *testing.T, mux *testHarness, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)

	return response
}

func TestDispatchMatchesServeMux(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-User", r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	})

	kernel := rest.New(rest.Options{
		Routes: func(r *rest.Router) {
			r.Get("/users/{id}", func(c *rest.Context) error {
				c.Resp.Header().Set("X-User", c.Req.Param("id"))
				return c.NoContent()
			})
		},
	})

	for _, tc := range []struct{ method, path string }{
		{"POST", "/users/1"},
		{"GET", "/users//1?q=2"},
		{"GET", "/missing"},
		{"GET", "/users/a%2Fb"},
		{"HEAD", "/users/2"},
	} {
		want := httptest.NewRecorder()
		mux.ServeHTTP(want, httptest.NewRequest(tc.method, tc.path, nil))

		got := httptest.NewRecorder()
		kernel.ServeHTTP(got, httptest.NewRequest(tc.method, tc.path, nil))
		if got.Code != want.Code {
			t.Errorf("%s %s: status = %d, want %d", tc.method, tc.path, got.Code, want.Code)
		}

		for _, name := range []string{"Allow", "Location", "X-User"} {
			if got.Header().Get(name) != want.Header().Get(name) {
				t.Errorf("%s %s: %s = %q, want %q", tc.method, tc.path, name, got.Header().Get(name), want.Header().Get(name))
			}
		}
	}
}

func TestReplies(t *testing.T) {
	for _, test := range []struct {
		name    string
		handler rest.Handler
		status  int
		body    string
	}{
		{"JSON", func(c *rest.Context) error { return c.JSON(map[string]int{"id": 1}) }, 200, `{"id":1}`},
		{"JSON created", func(c *rest.Context) error { return c.JSON("created").Status(201) }, 201, `"created"`},
		{"Text", func(c *rest.Context) error { return c.Text("hello") }, 200, "hello"},
		{"HTML", func(c *rest.Context) error { return c.HTML("<b>hi</b>") }, 200, "<b>hi</b>"},
		{"NoContent", func(c *rest.Context) error { return c.NoContent() }, 204, ""},
		{"ResetContent", func(c *rest.Context) error { return c.Text("omitted").Status(205) }, 205, ""},
		{"NotModified", func(c *rest.Context) error { return c.Text("omitted").Status(304) }, 304, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Router.Get("/", test.handler)
			handler := serveStandard(t, mux)

			response := serve(handler, "GET", "/", "", "")
			if response.Code != test.status || response.Body.String() != test.body {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestStandardMissesUseStandardSemantics(t *testing.T) {
	for _, test := range []struct {
		name   string
		method string
		path   string
		status int
		body   string
		allow  string
	}{
		{"missing route", "GET", "/missing", 404, `{"message":"Not Found"}`, ""},
		{"method mismatch", "POST", "/users", 405, `{"message":"Method Not Allowed"}`, "GET, HEAD"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Router.Get("/users", func(c *rest.Context) error { return c.NoContent() })
			handler := serveStandard(t, mux)

			response := serve(handler, test.method, test.path, "", "")
			if response.Code != test.status || response.Body.String() != test.body {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}

			if test.allow != "" && response.Header().Get("Allow") != test.allow {
				t.Fatalf("Allow: %q", response.Header().Get("Allow"))
			}
		})
	}
}

func TestBusinessErrorBecomesJSON500(t *testing.T) {
	mux := newMux()
	mux.Router.Get("/", func(c *rest.Context) error { return errors.New("secret") })
	handler := serveStandard(t, mux)

	response := serve(handler, "GET", "/", "", "")
	if response.Code != 500 || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

type createUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (f *createUser) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required),
		rule.Field(&f.Email, rule.Required, rule.Email),
	)
}

func TestJSONBinding(t *testing.T) {
	mux := newMux()
	mux.Router.Post("/users", func(c *rest.Context) error {
		input := new(createUser)
		if err := c.Req.BindInto(input); err != nil {
			return err
		}

		return c.JSON(input)
	})
	handler := serveStandard(t, mux)

	response := serve(handler, "POST", "/users", "application/json", `{"name":"Ada","email":"ada@example.com"}`)
	if response.Code != 200 || response.Body.String() != `{"name":"Ada","email":"ada@example.com"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestValidationErrorBecomes422(t *testing.T) {
	mux := newMux()
	mux.Router.Post("/users", func(c *rest.Context) error {
		_, err := c.Req.Validate[createUser]()

		return err
	})
	handler := serveStandard(t, mux)

	response := serve(handler, "POST", "/users", "application/json", `{"email":"bad"}`)
	if response.Code != 422 {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestConcurrentRequests(t *testing.T) {
	mux := newMux()
	mux.Router.Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })
	handler := serveStandard(t, mux)

	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			id := strconv.Itoa(i)
			response := serve(handler, "GET", "/users/"+id, "", "")
			if response.Code != 200 || response.Body.String() != id {
				t.Errorf("concurrent: %d %q", response.Code, response.Body.String())
			}
		})
	}

	group.Wait()
}

func benchmarkRequest(method, target string) *http.Request {
	request := httptest.NewRequest(method, target, nil)

	return request
}

func BenchmarkStaticText(b *testing.B) {
	mux := rest.New(rest.Options{Routes: func(r *rest.Router) {
		r.Get("/static", func(c *rest.Context) error { return c.Text("Hello, World!") })
	}})
	request := benchmarkRequest(http.MethodGet, "/static")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkServeMuxStatic(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Hello, World!")
	})
	request := benchmarkRequest(http.MethodGet, "/static")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkParamText(b *testing.B) {
	mux := rest.New(rest.Options{Routes: func(r *rest.Router) {
		r.Get("/users/{id}", func(c *rest.Context) error { return c.Text("user " + c.Req.Param("id")) })
	}})
	request := benchmarkRequest(http.MethodGet, "/users/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkServeMuxParamText(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "user "+r.PathValue("id"))
	})
	request := benchmarkRequest(http.MethodGet, "/users/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkParamJSON(b *testing.B) {
	mux := rest.New(rest.Options{Routes: func(r *rest.Router) {
		r.Get("/json/{id}", func(c *rest.Context) error {
			return c.JSON(map[string]string{"id": c.Req.Param("id"), "name": "luna"})
		})
	}})
	request := benchmarkRequest(http.MethodGet, "/json/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func BenchmarkServeMuxParamJSON(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /json/{id}", func(w http.ResponseWriter, r *http.Request) {
		body, err := json.Marshal(map[string]string{"id": r.PathValue("id"), "name": "luna"})
		if err != nil {
			panic(err)
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
	})
	request := benchmarkRequest(http.MethodGet, "/json/42")
	recorder := httptest.NewRecorder()

	b.ReportAllocs()
	b.ResetTimer()

	for range b.N {
		mux.ServeHTTP(recorder, request)
	}
}

func TestRouterFreezesOnlyAfterSuccessfulCompilation(t *testing.T) {
	router := rest.NewRouter()
	handle := func(c *rest.Context) error { return c.NoContent() }
	router.Get("/one", handle).Name("one")
	second := router.Get("/two", handle).Name("one")

	if _, err := router.Handler(); err == nil {
		t.Fatal("duplicate route name accepted")
	}

	second.Name("two")
	for range 2 {
		handler, err := router.Handler()
		if err != nil {
			t.Fatal(err)
		}

		response := httptest.NewRecorder()
		kernel := rest.Kernel{Handler: handler}
		kernel.ServeHTTP(response, httptest.NewRequest("GET", "/two", nil))
		if response.Code != http.StatusNoContent {
			t.Fatalf("status = %d", response.Code)
		}
	}

	defer func() {
		if recover() == nil {
			t.Fatal("compiled route remained mutable")
		}
	}()
	second.Name("changed")
}

func TestRouterScopeAfterFreeze(t *testing.T) {
	r := rest.NewRouter()
	if _, err := r.Handler(); err != nil {
		t.Fatal(err)
	}

	next := func(c *rest.Context, h rest.Handler) error { return h(c) }
	api := r.Prefix("/api").Host("example.com").Name("api.").
		Middleware(next).Timeout(0).Limits(rest.Limits{Fields: 5})

	api.Group(func(group *rest.Router) {
		defer func() {
			if recover() == nil {
				t.Fatal("derived router accepted a route after compilation")
			}
		}()
		group.Get("/users", func(c *rest.Context) error { return c.NoContent() })
	})
}

func TestRouterDeriveDuringCompilation(t *testing.T) {
	r := rest.NewRouter()
	r.Get("/health", func(c *rest.Context) error { return c.NoContent() })

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := r.Prefix("/api").Name("api.").Handler(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}
