package luna

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

func TestAppRoutingAndMiddleware(t *testing.T) {
	mux := rest.New(rest.Options{
		Middleware: []rest.Middleware{
			func(c *rest.Context, next rest.Handler) error {
				c.Header().Set("X-Global", "yes")
				return next(c)
			},
		},
	})
	app := New(Options{Rest: mux})
	app.Prefix("/api").Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Header().Set("X-Group", "yes")
		return next(c)
	}).Group(func(api *rest.Router) {
		api.Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })
	})

	tests := []struct {
		name   string
		path   string
		code   int
		global string
		group  string
	}{
		{name: "group route", path: "/api/users/42", code: http.StatusOK, global: "yes", group: "yes"},
		{name: "missing route", path: "/missing", code: http.StatusNotFound, global: "yes"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp := serve(t, app, httptest.NewRequest(http.MethodGet, test.path, nil))
			assert.Equal(t, test.code, resp.Code)
			assert.Equal(t, test.global, resp.Header().Get("X-Global"))
			assert.Equal(t, test.group, resp.Header().Get("X-Group"))
		})
	}
}

func TestAppCustomErrorMapping(t *testing.T) {
	missing := errors.New("business error")
	mux := rest.New(rest.Options{
		Middleware: []rest.Middleware{
			middleware.Errors(func(policy *rest.Errors) {
				policy.Handler(func(c *rest.Context, err error) error {
					require.ErrorIs(t, err, missing)
					return c.JSON(map[string]string{"message": "not found"}).Status(http.StatusNotFound)
				})
			}),
		},
	})
	app := New(Options{Rest: mux})
	app.Get("/", func(c *rest.Context) error { return missing })

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusNotFound, resp.Code)
	assert.Equal(t, `{"message":"not found"}`, resp.Body.String())
}

func TestAppMiddlewareCreatesRouteScope(t *testing.T) {
	app := New()
	app.Middleware(func(c *rest.Context, next rest.Handler) error {
		c.Header().Set("X-Auth", "yes")
		return next(c)
	}).Get("/private", func(c *rest.Context) error { return c.NoContent() })
	app.Get("/public", func(c *rest.Context) error { return c.NoContent() })

	tests := []struct {
		name string
		path string
		auth string
	}{
		{name: "private route", path: "/private", auth: "yes"},
		{name: "public route", path: "/public"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			resp := serve(t, app, httptest.NewRequest(http.MethodGet, test.path, nil))
			assert.Equal(t, http.StatusNoContent, resp.Code)
			assert.Equal(t, test.auth, resp.Header().Get("X-Auth"))
		})
	}
}

func TestRunLeavesProcessLogger(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	held := listen(t)
	port := held.Addr().(*net.TCPAddr).Port
	options := Options{
		Configure: func(c *Config) {
			c.Server.Host = "127.0.0.1"
			c.Server.Port = port
		},
		Logger: slog.New(slog.NewJSONHandler(nopWriter{}, nil)),
	}
	app := New(options)

	err := app.Run()
	require.Error(t, err, "listen should fail")
	assert.Same(t, previous, slog.Default(), "Run changed the process logger")
	assert.NotSame(t, app.Logger(), slog.Default(), "application and process loggers should remain separate")
}

func TestNewWrapsPrebuiltMux(t *testing.T) {
	mux := rest.New()
	mux.Get("/ping", func(c *rest.Context) error { return c.Text("pong") })
	app := New(Options{Rest: mux})

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/ping", nil))
	assert.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "pong", resp.Body.String())
}

func TestNewWithoutOptionsBuildsUsableApp(t *testing.T) {
	app := New()
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusNoContent, resp.Code)
}

func TestNewRejectsSecondOptions(t *testing.T) {
	requirePanic(t, func() {
		New(Options{}, Options{})
	})
}

func TestRunContextStopsWhenCancelled(t *testing.T) {
	app := New(Options{Configure: func(cfg *Config) {
		cfg.Server.Host = "127.0.0.1"
		cfg.Server.Port = 0
	}})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.RunContext(ctx) }()
	cancel()

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		require.Fail(t, "RunContext did not return after cancellation")
	}
}

func TestGlobalMiddlewareOrder(t *testing.T) {
	var order string
	trace := func(name string) rest.Middleware {
		return func(c *rest.Context, next rest.Handler) error {
			order += name
			return next(c)
		}
	}
	middleware := []rest.Middleware{trace("A"), trace("B"), trace("C")}
	app := New(Options{Rest: rest.New(rest.Options{Middleware: middleware})})
	app.Get("/", func(c *rest.Context) error { return c.Text(order) }).Middleware(trace("D"))

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, "ABCD", resp.Body.String())
}

func TestNewDefersServiceBuildsAndFinalizesRoutesOnFirstRequest(t *testing.T) {
	var builds atomic.Int32
	app := New(Options{Services: Services(func(Runtime) (*appServices, error) {
		builds.Add(1)
		return &appServices{Name: "ready"}, nil
	})})

	app.Get("/after-new", func(c *rest.Context) error { return c.Text("ok") })
	assert.Zero(t, builds.Load(), "New built services")
	require.NoError(t, app.prepare())
	assert.Equal(t, int32(1), builds.Load())
	require.NoError(t, app.prepare())
	assert.Equal(t, int32(1), builds.Load(), "repeated prepare rebuilt services")

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/after-new", nil))
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "ok", resp.Body.String())

	requirePanic(t, func() {
		app.Get("/too-late", func(c *rest.Context) error { return c.NoContent() })
	})
}

func TestInvalidRouteDeclarationFailsBeforeServiceBuild(t *testing.T) {
	var builds atomic.Int32
	app := New(Options{Services: Services(func(Runtime) (*appServices, error) {
		builds.Add(1)
		return &appServices{Name: "unused"}, nil
	})})
	handle := func(c *rest.Context) error { return c.Text("first") }
	app.Get("/first", handle).Name("same")
	app.Get("/second", handle).Name("same")

	err := app.prepare()
	require.Error(t, err)
	assert.Zero(t, builds.Load(), "services were built for an invalid declaration")
}

func TestInvalidProxyConfigurationPanicsAtConstruction(t *testing.T) {
	tests := []struct {
		name    string
		proxies []string
	}{
		{name: "not cidr or ip", proxies: []string{"not-a-cidr-or-ip"}},
		{name: "invalid cidr", proxies: []string{"10.0.0.0/33"}},
		{name: "invalid address after valid", proxies: []string{"127.0.0.1", "bad"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requirePanic(t, func() {
				New(Options{Rest: rest.New(rest.Options{Proxies: test.proxies})})
			})
		})
	}
}

func TestProxiesReachMuxClientIP(t *testing.T) {
	tests := []struct {
		name      string
		proxies   []string
		remote    string
		forwarded string
		want      string
	}{
		{
			name:      "trusted proxy",
			proxies:   []string{"127.0.0.0/8"},
			remote:    "127.0.0.1:43210",
			forwarded: "203.0.113.9",
			want:      "203.0.113.9",
		},
		{
			name:      "untrusted proxy",
			remote:    "198.51.100.10:43210",
			forwarded: "203.0.113.9",
			want:      "198.51.100.10",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := New(Options{Rest: rest.New(rest.Options{Proxies: test.proxies})})
			app.Get("/ip", func(c *rest.Context) error { return c.Text(c.Req.ClientIP()) })

			req := httptest.NewRequest(http.MethodGet, "/ip", nil)
			req.RemoteAddr = test.remote
			req.Header.Set("X-Forwarded-For", test.forwarded)
			resp := serve(t, app, req)
			require.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, test.want, resp.Body.String())
		})
	}
}

// Check production dependencies, including indirect imports, without test fixtures.
func TestComponentBoundaries(t *testing.T) {
	const module = "github.com/Cappucci-no/luna"
	tests := []struct {
		name    string
		pkg     string
		allowed string
	}{
		{name: "root package", pkg: ".", allowed: "rest rest/middleware log validation"},
		{name: "rest", pkg: "./rest", allowed: "validation"},
		{name: "config env", pkg: "./config/env"},
		{name: "log", pkg: "./log"},
		{name: "validation", pkg: "./validation"},
		{name: "validation rule", pkg: "./validation/rule", allowed: "validation"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			out, err := exec.Command("go", "list", "-f", `{{join .Deps " "}}`, test.pkg).Output()
			require.NoError(t, err)

			for _, dep := range strings.Fields(string(out)) {
				unexpected := dep == module ||
					strings.HasPrefix(dep, module+"/") && !slices.Contains(strings.Fields(test.allowed), strings.TrimPrefix(dep, module+"/"))
				assert.Falsef(t, unexpected, "%s unexpectedly depends on %s", test.pkg, dep)
			}
		})
	}
}

func serve(t *testing.T, app *App, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	resp := httptest.NewRecorder()
	app.ServeHTTP(resp, req)

	return resp
}

func requirePanic(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			require.Fail(t, "expected panic")
		}
	}()
	fn()
}
