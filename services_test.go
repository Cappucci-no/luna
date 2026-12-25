package luna

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/config/env"
	"github.com/Cappucci-no/luna/rest"
)

type appServices struct{ Name string }

func TestServicesBuildOnceAndReachHandler(t *testing.T) {
	builds := 0
	options := Options{}
	options.Services = Services(func(runtime Runtime) (*appServices, error) {
		builds++
		assert.NotNil(t, runtime.Logger(), "runtime logger is nil")
		assert.Equal(t, DefaultConfig().Server.Port, runtime.Config().Server.Port)

		return &appServices{Name: "luna"}, nil
	})
	app := New(options)
	app.Get("/services", func(c *rest.Context) error {
		services, ok := ServicesOf[*appServices](c)
		if !ok || services == nil {
			return errors.New("services missing")
		}

		return c.Text(services.Name)
	})

	for range 2 {
		require.NoError(t, app.prepare())
	}
	assert.Equal(t, 1, builds)

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/services", nil))
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "luna", resp.Body.String())
}

func TestServicesOfRejectsOtherType(t *testing.T) {
	var (
		rejected bool
		observed appServices
	)
	options := Options{}
	options.Services = Services(func(Runtime) (*appServices, error) {
		return &appServices{Name: "luna"}, nil
	})
	app := New(options)
	app.Get("/", func(c *rest.Context) error {
		observed, rejected = ServicesOf[appServices](c)

		return c.NoContent()
	})
	require.NoError(t, app.prepare())

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusNoContent, resp.Code)
	assert.False(t, rejected, "wrong type accepted")
	assert.Empty(t, observed.Name)
}

func TestServicesBuildFailureBlocksServe(t *testing.T) {
	sentinel := errors.New("database unavailable")
	options := Options{}
	options.Services = Services(func(Runtime) (*appServices, error) { return nil, sentinel })
	app := New(options)
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	require.ErrorIs(t, app.Serve(context.Background(), listener), sentinel)
	require.ErrorIs(t, app.prepare(), sentinel)
}

func TestServicesHooksRunInReverseOnce(t *testing.T) {
	hookErr := errors.New("flush failed")
	var order []string
	options := Options{}
	options.Services = Services(func(runtime Runtime) (*appServices, error) {
		runtime.OnShutdown(func(context.Context) error {
			order = append(order, "first")

			return nil
		})
		runtime.OnShutdown(func(context.Context) error {
			order = append(order, "second")

			return hookErr
		})
		runtime.OnShutdown(nil)

		return &appServices{Name: "luna"}, nil
	})
	app := New(options)
	require.NoError(t, app.prepare())

	for range 2 {
		require.ErrorIs(t, app.Close(), hookErr)
	}
	assert.Equal(t, []string{"second", "first"}, order)
}

func TestDirectServeBuildsServices(t *testing.T) {
	builds := 0
	options := Options{}
	options.Services = Services(func(Runtime) (*appServices, error) {
		builds++

		return &appServices{Name: "direct"}, nil
	})
	app := New(options)
	app.Get("/services", func(c *rest.Context) error {
		services, ok := ServicesOf[*appServices](c)
		if !ok {
			return errors.New("services missing")
		}

		return c.Text(services.Name)
	})

	for range 2 {
		resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/services", nil))
		require.Equal(t, http.StatusOK, resp.Code)
		assert.Equal(t, "direct", resp.Body.String())
	}
	assert.Equal(t, 1, builds, "services built more than once")
}

func TestDirectServeReportsBuildFailure(t *testing.T) {
	options := Options{}
	options.Services = Services(func(Runtime) (*appServices, error) {
		return nil, errors.New("database unavailable")
	})
	app := New(options)
	app.Get("/services", func(c *rest.Context) error { return c.Text("served") })

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/services", nil))
	assert.Equal(t, http.StatusServiceUnavailable, resp.Code)
	assert.Contains(t, resp.Body.String(), "Service Unavailable")

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	require.Error(t, app.Serve(context.Background(), listener), "Serve served a half built application")
}

func TestServicesReceiveResolvedConfig(t *testing.T) {
	app := New(Options{
		Configure: func(c *Config) { c.App.Name = "shop" },
		Services: Services(func(rt Runtime) (*appServices, error) {
			require.Equal(t, "shop", rt.Config().App.Name, "missing configured name")
			return &appServices{Name: rt.Config().App.Name}, nil
		}),
	})
	require.NoError(t, app.prepare())
	assert.Nil(t, app.builder, "startup builder retained")
}

func TestServiceEnvFailureCleansUp(t *testing.T) {
	t.Setenv("SHOP_NAME", "")
	closed := 0
	app := New(Options{Services: Services(func(rt Runtime) (*appServices, error) {
		rt.OnShutdown(func(context.Context) error { closed++; return nil })
		name, err := env.Require("SHOP_NAME")
		return &appServices{Name: name}, err
	})})

	err := app.prepare()
	require.Error(t, err)
	assert.ErrorContains(t, err, "SHOP_NAME")
	assert.Equal(t, 1, closed, "cleanup calls")
	assert.Nil(t, app.services)
}

func TestFailedStartupReleasesHooksRegisteredByPartialServiceBuild(t *testing.T) {
	sentinel := errors.New("database unavailable")
	hookErr := errors.New("connection close failed")
	var hooks atomic.Int32
	app := New(Options{Services: Services(func(runtime Runtime) (*appServices, error) {
		runtime.OnShutdown(func(context.Context) error {
			hooks.Add(1)
			return hookErr
		})

		return nil, sentinel
	})})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	err := app.Run("127.0.0.1:0")
	require.Error(t, err)
	assert.ErrorIs(t, err, sentinel)
	assert.ErrorIs(t, err, hookErr)
	assert.Equal(t, int32(1), hooks.Load(), "cleanup hooks did not run once")
}

func TestRESTMiddlewareSeesApplicationServices(t *testing.T) {
	var observed string
	mux := rest.New(rest.Options{Middleware: []rest.Middleware{
		func(c *rest.Context, next rest.Handler) error {
			services, ok := ServicesOf[*appServices](c)
			if ok && services != nil {
				observed = services.Name
			}

			return next(c)
		},
	}})
	app := New(Options{
		Rest: mux,
		Services: Services(func(Runtime) (*appServices, error) {
			return &appServices{Name: "inventory"}, nil
		}),
	})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusNoContent, resp.Code)
	assert.Equal(t, "inventory", observed)
}

func TestConcurrentFirstRequestsPrepareOnceAndShareServices(t *testing.T) {
	var builds atomic.Int32
	app := New(Options{Services: Services(func(Runtime) (*appServices, error) {
		builds.Add(1)
		time.Sleep(5 * time.Millisecond)
		return &appServices{Name: "shared"}, nil
	})})
	app.Get("/services", func(c *rest.Context) error {
		services, ok := ServicesOf[*appServices](c)
		if !ok || services == nil {
			return errors.New("services unavailable")
		}

		return c.Text(services.Name)
	})
	require.Zero(t, builds.Load(), "New built services eagerly")

	const requests = 64
	var wg sync.WaitGroup
	wg.Add(requests)
	failures := make(chan string, requests)
	for range requests {
		go func() {
			defer wg.Done()
			resp := httptest.NewRecorder()
			app.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/services", nil))
			if resp.Code != http.StatusOK || resp.Body.String() != "shared" {
				failures <- resp.Body.String()
			}
		}()
	}
	wg.Wait()
	close(failures)

	for body := range failures {
		assert.Failf(t, "request failed", "body %q", body)
	}
	assert.Equal(t, int32(1), builds.Load(), "services rebuilt across concurrent requests")
}

func TestWithoutServicesLeavesRequestScopeEmpty(t *testing.T) {
	app := New()
	app.Get("/", func(c *rest.Context) error {
		if _, ok := ServicesOf[*appServices](c); ok {
			return errors.New("unexpected services")
		}
		return c.NoContent()
	})
	require.NoError(t, app.prepare())
	assert.Nil(t, app.services, "stored an empty service scope")

	resp := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusNoContent, resp.Code)
}
