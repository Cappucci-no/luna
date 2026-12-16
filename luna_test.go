package luna

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

func applicationOptions() Options {
	return Options{}
}

// serve runs one request through the app's Mux, which is the http.Handler the
// application server owns.
func serve(t *testing.T, app *App, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	response := httptest.NewRecorder()
	app.Mux.ServeHTTP(response, request)

	return response
}

func TestAppRoutingAndMiddleware(t *testing.T) {
	options := applicationOptions()
	options.Middleware = func(chain *rest.Chain) {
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

func TestAppCopiesRequestPolicy(t *testing.T) {
	options := applicationOptions()

	// The callback's Config is the caller's own value; mutating it after New must
	// not reach the running application.
	configured := &Config{}
	options.Configure = func(c *Config) {
		configured = c
		c.Server.MaxInputVars = 1
	}

	app := New(options)
	configured.Server.MaxInputVars = 100

	app.Post("/", func(c *rest.Context) error {
		_, err := c.Req.FormValue("name")

		return err
	})

	request := httptest.NewRequest("POST", "/", strings.NewReader("name=Luna&age=3"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response := serve(t, app, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("caller mutation changed request limits: %d %s", response.Code, response.Body.String())
	}
}

func TestAppCustomErrorMapping(t *testing.T) {
	missing := errors.New("business error")
	options := applicationOptions()
	options.Errors = func(errors *rest.Errors) {
		errors.Render(missing, func(c *rest.Context, err error) error {
			if err != missing {
				t.Fatalf("business error changed: %v", err)
			}

			return c.Status(http.StatusNotFound).JSON(map[string]string{"message": "not found"})
		})
	}
	app := New(options)
	app.Get("/", func(c *rest.Context) error { return missing })
	response := serve(t, app, httptest.NewRequest("GET", "/", nil))
	if response.Code != 404 || response.Body.String() != `{"message":"not found"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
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

func TestRunInstallsProcessLogger(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	// A port held by a live listener is the realistic bind failure: the settings
	// themselves are valid, only the socket is taken.
	held := listen(t)
	port := held.Addr().(*net.TCPAddr).Port

	options := applicationOptions()
	options.Configure = func(c *Config) {
		c.Server.Host = "127.0.0.1"
		c.Server.Port = port
	}
	options.Logger = slog.New(slog.NewJSONHandler(nopWriter{}, nil))
	app := New(options)

	// Run installs the logger before it listens, so a listen failure still proves
	// the process was handed the application logger.
	if err := app.Run(); err == nil {
		t.Fatal("listen should fail")
	}
	if slog.Default() != app.Logger() {
		t.Fatal("Run did not install the application logger")
	}
}

// TestNewRegistersOptionRoutes proves Routes runs while the App is built, so a
// module's own router function composes without a second wiring step.
func TestNewRegistersOptionRoutes(t *testing.T) {
	app := New(Options{Routes: func(r *rest.Router) {
		r.Get("/ping", func(c *rest.Context) error { return c.Text("pong") })
	}})

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if response.Code != http.StatusOK || response.Body.String() != "pong" {
		t.Fatalf("ping: %d %q", response.Code, response.Body.String())
	}
}

// TestNewWithoutOptionsBuildsUsableApp proves the minimal entry point: no
// Options, the default server, routes registered directly on the app.
func TestNewWithoutOptionsBuildsUsableApp(t *testing.T) {
	app := New()
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	if code := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil)).Code; code != http.StatusNoContent {
		t.Fatalf("code %d", code)
	}
}

// TestNewRejectsSecondOptions keeps configuration a single declaration: two
// Options would need a merge policy the framework does not have.
func TestNewRejectsSecondOptions(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for a second Options")
		}
	}()

	New(Options{}, Options{})
}

// TestRunContextStopsWhenCancelled proves the host's context owns the lifetime.
func TestRunContextStopsWhenCancelled(t *testing.T) {
	options := applicationOptions()
	options.Configure = func(config *Config) {
		config.Server.Host = "127.0.0.1"
		config.Server.Port = 0
	}
	app := New(options)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.RunContext(ctx) }()
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunContext: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunContext did not return after cancellation")
	}
}
