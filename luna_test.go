package luna

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine/native"
)

func applicationOptions() Options {
	return Options{REST: rest.Options{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}}
}

// serve runs one request through the app's engine, which is Standard by default.
func serve(t *testing.T, app *App, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	engine, err := app.Mux.Engine()
	if err != nil {
		t.Fatal(err)
	}

	standard, ok := engine.(*native.Standard)
	if !ok {
		t.Fatalf("default engine: %T", engine)
	}

	response := httptest.NewRecorder()
	standard.ServeHTTP(response, request)

	return response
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
		path   string
		code   int
		global string
		group  string
	}{
		// A matched route runs the global and scoped middleware.
		{"/api/users/42", 200, "yes", "yes"},
		// Standard owns the 404 body and skips middleware, keeping its semantics.
		{"/missing", 404, "", ""},
	} {
		response := serve(t, app, httptest.NewRequest("GET", test.path, nil))
		if response.Code != test.code || response.Header().Get("X-Global") != test.global ||
			response.Header().Get("X-Group") != test.group {
			t.Fatalf("response: %d %v", response.Code, response.Header())
		}
	}
}

func TestAppUsesCopiedRESTConfig(t *testing.T) {
	config := rest.DefaultConfig()
	config.MaxBodyBytes = 4
	options := applicationOptions()
	options.REST.Config = func(c *rest.Config) {
		*c = config
	}
	app := New(options)
	config.MaxBodyBytes = 0
	app.Post("/", func(c *rest.Context) error {
		var input any
		return c.Req.BindJSONInto(&input)
	})
	response := serve(t, app, httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"Luna"}`)))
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
	response := serve(t, app, httptest.NewRequest("GET", "/", nil))
	if response.Code != 404 || response.Body.String() != `{"message":"not found"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

// recordingEngine captures the patterns the Mux registers on it.
type recordingEngine struct {
	patterns []rest.Pattern
}

func (e *recordingEngine) Handle(pattern rest.Pattern, _ rest.Endpoint) {
	e.patterns = append(e.patterns, pattern)
}

func (e *recordingEngine) Serve(net.Listener) error       { return nil }
func (e *recordingEngine) Shutdown(context.Context) error { return nil }
func (e *recordingEngine) Close() error                   { return nil }

func TestAppSelectsRESTEngine(t *testing.T) {
	engine := &recordingEngine{}
	opts := applicationOptions()
	opts.REST.Config = func(c *rest.Config) { c.MaxBodyBytes = 0 }
	// The builder only creates the engine; the Mux registers the routes on it.
	opts.REST.Engine = func() (rest.Engine, error) { return engine, nil }
	app := New(opts)
	app.Get("/health", func(c *rest.Context) error { return c.Text("healthy") })

	built, err := app.Mux.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if built != engine {
		t.Fatalf("engine: %T", built)
	}

	if len(engine.patterns) != 1 || engine.patterns[0].Method != "GET" || engine.patterns[0].Path != "/health" {
		t.Fatalf("registered patterns: %+v", engine.patterns)
	}

	// The builder runs once; later lookups reuse the built engine.
	if again, _ := app.Mux.Engine(); again != engine {
		t.Fatalf("engine rebuilt: %T", again)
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
		response := serve(t, app, httptest.NewRequest("GET", test.path, nil))
		if response.Code != 204 || response.Header().Get("X-Auth") != test.auth {
			t.Fatalf("%s: status=%d auth=%q", test.path, response.Code, response.Header().Get("X-Auth"))
		}
	}
}
