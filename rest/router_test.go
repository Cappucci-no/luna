package rest

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// testOptions returns Options with a discard logger for quiet tests.
func testOptions() Options {
	var options Options
	options.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	return options
}

// perform executes one request and returns the recorded response.
func perform(handler http.Handler, method, target, contentType, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	return response
}

func TestRouteScopesAndMiddlewareOrder(t *testing.T) {
	var calls []string
	mark := func(name string) Middleware {
		return func(c *Context, next Handler) error {
			calls = append(calls, name+" before")
			err := next(c)
			calls = append(calls, name+" after")

			return err
		}
	}

	options := testOptions()
	options.Middleware = func(c *Chain) { c.Append(mark("global")) }

	router := New(options)
	api := router.Prefix("/api").Middleware(mark("group"))
	api.Group(func(group *Router) {
		group.Get("/users/{id}", func(c *Context) error {
			calls = append(calls, "handler")

			return c.Text(c.Req.Param("id"))
		}).Middleware(mark("route"))
	})
	router.Get("/plain", func(c *Context) error { return c.Text("plain") })

	response := perform(router, "GET", "/api/users/a%2Fb", "", "")
	if response.Code != 200 || response.Body.String() != "a/b" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}

	want := []string{"global before", "group before", "route before", "handler", "route after", "group after", "global after"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("middleware: %v", calls)
	}

	for _, test := range []struct {
		name, method, path string
		status             int
	}{
		{"plain", "GET", "/plain", 200},
		{"missing", "GET", "/missing", 404},
		{"method mismatch", "POST", "/plain", 405},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls = nil

			response := perform(router, test.method, test.path, "", "")
			if response.Code != test.status {
				t.Fatalf("response: %d %v", response.Code, calls)
			}

			if test.status != 200 && !reflect.DeepEqual(calls, []string{"global before", "global after"}) {
				t.Fatalf("fallback: %v", calls)
			}
		})
	}

	if info := router.Routes()[0]; info.Path != "/api/users/{id}" {
		t.Fatalf("route info: %+v", info)
	}
}

func TestWalkPreservesOrderAndStopsOnError(t *testing.T) {
	router := New(testOptions())
	router.Get("/first", func(c *Context) error { return c.NoContent() }).Name("first")
	router.Get("/second", func(c *Context) error { return c.NoContent() }).Name("second")

	var names []string
	if err := router.Walk(func(info RouteInfo) error {
		names = append(names, info.Name)

		return nil
	}); err != nil || !reflect.DeepEqual(names, []string{"first", "second"}) {
		t.Fatalf("walk order: %v, error: %v", names, err)
	}

	stop := errors.New("stop walking")
	calls := 0
	err := router.Walk(func(RouteInfo) error {
		calls++

		return stop
	})
	if err != stop || calls != 1 {
		t.Fatalf("walk did not stop: calls=%d, error=%v", calls, err)
	}
}

func TestConflictingRoutesFailAtRegistration(t *testing.T) {
	router := New(testOptions())
	router.Get("/users/{id}", func(c *Context) error { return c.NoContent() })

	defer func() {
		if recover() == nil {
			t.Fatal("conflicting routes were accepted")
		}
	}()

	router.Get("/users/{id}", func(c *Context) error { return c.NoContent() })
}

func TestHostRoutingAndStandardHandler(t *testing.T) {
	router := New(testOptions())
	router.Host("api.example.com").HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Legacy", "yes")
		fmt.Fprint(w, "ok")
	})

	for _, test := range []struct {
		target string
		code   int
	}{
		{"http://api.example.com/health", 200},
		{"http://other.example.com/health", 404},
	} {
		t.Run(test.target, func(t *testing.T) {
			response := perform(router, "GET", test.target, "", "")
			if response.Code != test.code {
				t.Fatalf("status: %d", response.Code)
			}

			if test.code == 200 && (response.Body.String() != "ok" || response.Header().Get("X-Legacy") != "yes") {
				t.Fatalf("standard handler: %+v", response)
			}
		})
	}
}

func TestConcurrentFirstRequests(t *testing.T) {
	router := New(testOptions())
	scope := router.Middleware(func(c *Context, next Handler) error {
		c.Header("X-Scope", "yes")

		return next(c)
	})
	scope.Get("/users/{id}", func(c *Context) error { return c.Text(c.Req.Param("id")) })

	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			id := fmt.Sprint(i)

			response := perform(router, "GET", "/users/"+id, "", "")
			if response.Code != 200 || response.Body.String() != id || response.Header().Get("X-Scope") != "yes" {
				t.Errorf("concurrent response: %d %q", response.Code, response.Body.String())
			}
		})
	}

	group.Wait()
}

func TestDerivedRoutersShareRoutesAndIsolateAttributes(t *testing.T) {
	kernel := New()
	api := kernel.Prefix("/api")
	admin := api.Host("admin.example").Prefix("/v1")

	handler := func(c *Context) error { return c.NoContent() }
	admin.Group(func(r *Router) { r.Get("/users", handler) })
	api.Get("/users", handler)
	kernel.Get("/health", handler)

	want := []RouteInfo{
		{Method: "GET", Host: "admin.example", Path: "/api/v1/users"},
		{Method: "GET", Path: "/api/users"},
		{Method: "GET", Path: "/health"},
	}
	for _, r := range []*Router{&kernel.Router, api, admin} {
		if got := r.Routes(); !reflect.DeepEqual(got, want) {
			t.Fatalf("routes = %+v, want %+v", got, want)
		}
	}
}

func TestRouteNames(t *testing.T) {
	app := New()
	api := app.Name("api.")
	h := func(*Context) error { return nil }
	v1 := api.Name("v1.")

	v1.Get("/a", h).Name("old").Name("index")
	api.Get("/b", h).Name("show")
	v1.Get("/c", h)
	app.Get("/d", h).Name("root")

	for i, route := range app.Routes() {
		want := []string{"api.v1.index", "api.show", "", "root"}[i]
		if route.Name != want {
			t.Errorf("%s: got %q want %q", route.Path, route.Name, want)
		}
	}
}
