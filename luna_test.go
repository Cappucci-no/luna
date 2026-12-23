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

func serve(t *testing.T, app *App, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)

	return response
}

func TestAppRoutingAndMiddleware(t *testing.T) {
	options := Options{}
	options.Middleware = func(m *rest.Chain) {
		m.Append(func(c *rest.Context, next rest.Handler) error {
			c.Resp.Header().Set("X-Global", "yes")
			return next(c)
		})
	}
	app := New(options)
	app.Prefix("/api").Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Resp.Header().Set("X-Group", "yes")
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

		{"/api/users/42", 200, "yes", "yes"},

		{"/missing", 404, "yes", ""},
	} {
		response := serve(t, app, httptest.NewRequest("GET", test.path, nil))
		if response.Code != test.code || response.Header().Get("X-Global") != test.global ||
			response.Header().Get("X-Group") != test.group {
			t.Fatalf("response: %d %v", response.Code, response.Header())
		}
	}
}

func TestAppCopiesRequestPolicy(t *testing.T) {
	options := Options{}

	configured := &Config{}
	options.Configure = func(c *Config) {
		configured = c
		c.REST.Limits.Fields = 1
	}

	app := New(options)
	configured.REST.Limits.Fields = 100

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
	options := Options{}
	options.Errors = func(errors *rest.Errors) {
		errors.RenderFor(missing, func(c *rest.Context, err error) error {
			if err != missing {
				t.Fatalf("business error changed: %v", err)
			}

			return c.JSON(map[string]string{"message": "not found"}).Status(http.StatusNotFound)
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
	app := New()
	app.Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Resp.Header().Set("X-Auth", "yes")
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

	held := listen(t)
	port := held.Addr().(*net.TCPAddr).Port

	options := Options{}
	options.Configure = func(c *Config) {
		c.Server.Host = "127.0.0.1"
		c.Server.Port = port
	}
	options.Logger = slog.New(slog.NewJSONHandler(nopWriter{}, nil))
	app := New(options)

	if err := app.Run(); err == nil {
		t.Fatal("listen should fail")
	}
	if slog.Default() != app.Logger() {
		t.Fatal("Run did not install the application logger")
	}
}

func TestNewRegistersOptionRoutes(t *testing.T) {
	app := New(Options{Routes: func(r *rest.Router) {
		r.Get("/ping", func(c *rest.Context) error { return c.Text("pong") })
	}})

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/ping", nil))
	if response.Code != http.StatusOK || response.Body.String() != "pong" {
		t.Fatalf("ping: %d %q", response.Code, response.Body.String())
	}
}

func TestNewWithoutOptionsBuildsUsableApp(t *testing.T) {
	app := New()
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	if code := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil)).Code; code != http.StatusNoContent {
		t.Fatalf("code %d", code)
	}
}

func TestNewRejectsSecondOptions(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic for a second Options")
		}
	}()

	New(Options{}, Options{})
}

func TestRunContextStopsWhenCancelled(t *testing.T) {
	options := Options{}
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

func TestGlobalChainOrder(t *testing.T) {
	var order string
	trace := func(name string) rest.Middleware {
		return func(c *rest.Context, next rest.Handler) error {
			order += name
			return next(c)
		}
	}
	opts := Options{}
	opts.Middleware = func(chain *rest.Chain) {
		chain.Append(trace("B"), trace("C"))
		chain.Prepend(trace("A"))
	}
	app := New(opts)
	app.Get("/", func(c *rest.Context) error {
		return c.Text(order)
	}).Middleware(trace("D"))

	res := serve(t, app, httptest.NewRequest("GET", "/", nil))
	if got := res.Body.String(); got != "ABCD" {
		t.Fatalf("middleware order = %q", got)
	}
}
