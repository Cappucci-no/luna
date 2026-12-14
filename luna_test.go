package luna

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func applicationOptions() Options {
	return Options{REST: rest.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
}

func TestAppRoutingAndMiddleware(t *testing.T) {
	options := applicationOptions()
	options.REST.Middleware = func(chain *rest.Chain) {
		chain.Append(func(c *rest.Context, next rest.Handler) error {
			c.Header("X-Global", "yes")
			return next(c)
		})
	}
	app := New(options)
	app.Prefix("/api").Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Header("X-Group", "yes")
		return next(c)
	}).Group(func(api *rest.Router) {
		api.Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })
	})
	for _, test := range []struct {
		path  string
		code  int
		group string
	}{
		{"/api/users/42", 200, "yes"}, {"/missing", 404, ""},
	} {
		response := httptest.NewRecorder()
		app.ServeHTTP(response, httptest.NewRequest("GET", test.path, nil))
		if response.Code != test.code || response.Header().Get("X-Global") != "yes" ||
			response.Header().Get("X-Group") != test.group {
			t.Fatalf("response: %d %v", response.Code, response.Header())
		}
	}
}

func TestAppUsesCopiedRESTConfig(t *testing.T) {
	config := rest.DefaultConfig()
	config.MaxBodyBytes = 4
	options := applicationOptions()
	options.REST.Configure = func(c *rest.Config) { *c = config }
	app := New(options)
	config.MaxBodyBytes = 0
	app.Post("/", func(c *rest.Context) error {
		var input any
		return c.Req.BindJSONInto(&input)
	})
	response := httptest.NewRecorder()
	app.ServeHTTP(response, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"Luna"}`)))
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("caller mutation changed request limit: %d %s", response.Code, response.Body.String())
	}
}

func TestAppCustomErrorHandler(t *testing.T) {
	missing := errors.New("business error")
	app := New(applicationOptions())
	app.Get("/", func(c *rest.Context) error { return missing })
	app.SetErrorHandler(func(c *rest.Context, err error) {
		if err != missing {
			t.Fatalf("business error changed: %v", err)
		}
		_ = c.Status(404).JSON(map[string]string{"message": "not found"})
	})
	response := httptest.NewRecorder()
	app.ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
	if response.Code != 404 || response.Body.String() != `{"message":"not found"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestAppInjectsRoutingEngine(t *testing.T) {
	engine := http.NewServeMux()
	opts := applicationOptions()
	opts.REST.Engine = engine
	app := New(opts)
	app.Get("/health", func(c *rest.Context) error { return c.Text("healthy") })
	request := httptest.NewRequest("GET", "/health", nil)
	if _, pattern := engine.Handler(request); pattern != "GET /health" {
		t.Fatalf("application did not register on injected engine: %q", pattern)
	}
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	if response.Code != 200 || response.Body.String() != "healthy" {
		t.Fatalf("application response: %d %q", response.Code, response.Body.String())
	}
}

func TestAppMiddlewareCreatesRouteScope(t *testing.T) {
	app := New(applicationOptions())
	app.Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Header("X-Auth", "yes")
		return next(c)
	}).Get("/private", func(c *rest.Context) error { return c.NoContent() })
	app.Get("/public", func(c *rest.Context) error { return c.NoContent() })
	for _, test := range []struct{ path, auth string }{
		{"/private", "yes"}, {"/public", ""},
	} {
		response := httptest.NewRecorder()
		app.ServeHTTP(response, httptest.NewRequest("GET", test.path, nil))
		if response.Code != 204 || response.Header().Get("X-Auth") != test.auth {
			t.Fatalf("%s: status=%d auth=%q", test.path, response.Code, response.Header().Get("X-Auth"))
		}
	}
}
