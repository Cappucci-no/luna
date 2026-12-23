package luna

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/config/env"
	"github.com/Cappucci-no/luna/rest"
)

type appServices struct{ Name string }

func TestServicesBuildOnceAndReachHandler(t *testing.T) {
	builds := 0
	options := Options{}
	options.Services = Services(func(runtime Runtime) (*appServices, error) {
		builds++
		if runtime.Logger() == nil {
			t.Error("runtime logger is nil")
		}
		if runtime.Config().Server.Port != DefaultConfig().Server.Port {
			t.Errorf("runtime config port: %d", runtime.Config().Server.Port)
		}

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
		if err := app.prepare(); err != nil {
			t.Fatal(err)
		}
	}
	if builds != 1 {
		t.Fatalf("builds: %d", builds)
	}

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/services", nil))
	if response.Code != http.StatusOK || response.Body.String() != "luna" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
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
	if err := app.prepare(); err != nil {
		t.Fatal(err)
	}

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("response: %d", response.Code)
	}
	if rejected || observed.Name != "" {
		t.Fatalf("wrong type accepted: %v %#v", rejected, observed)
	}
}

func TestServicesBuildFailureBlocksServe(t *testing.T) {
	sentinel := errors.New("database unavailable")
	options := Options{}
	options.Services = Services(func(Runtime) (*appServices, error) { return nil, sentinel })
	app := New(options)
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	if err := app.Serve(context.Background(), listener); !errors.Is(err, sentinel) {
		t.Fatalf("serve error: %v", err)
	}

	if err := app.prepare(); !errors.Is(err, sentinel) {
		t.Fatalf("retry error: %v", err)
	}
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
	if err := app.prepare(); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := app.Close(); !errors.Is(err, hookErr) {
			t.Fatalf("close error: %v", err)
		}
	}

	if len(order) != 2 || order[0] != "second" || order[1] != "first" {
		t.Fatalf("hook order: %v", order)
	}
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
		response := serve(t, app, httptest.NewRequest(http.MethodGet, "/services", nil))
		if response.Code != http.StatusOK || response.Body.String() != "direct" {
			t.Fatalf("status: %d, body: %s", response.Code, response.Body)
		}
	}

	if builds != 1 {
		t.Fatalf("built %d times, want once", builds)
	}
}

func TestDirectServeReportsBuildFailure(t *testing.T) {
	options := Options{}
	options.Services = Services(func(Runtime) (*appServices, error) {
		return nil, errors.New("database unavailable")
	})
	app := New(options)
	app.Get("/services", func(c *rest.Context) error { return c.Text("served") })

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/services", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status: %d, body: %s", response.Code, response.Body)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	if err := app.Serve(context.Background(), listener); err == nil {
		t.Fatal("Serve served a half built application")
	}
}

func TestServicesReceiveResolvedConfig(t *testing.T) {
	app := New(Options{
		Configure: func(c *Config) { c.App.Name = "shop" },
		Services: Services(func(rt Runtime) (*appServices, error) {
			if rt.Config().App.Name != "shop" {
				t.Fatal("missing configured name")
			}
			return &appServices{Name: rt.Config().App.Name}, nil
		}),
	})
	if err := app.prepare(); err != nil {
		t.Fatal(err)
	}
	if app.builder != nil {
		t.Fatal("startup builder retained")
	}
}

func TestServiceEnvFailureCleansUp(t *testing.T) {
	t.Setenv("SHOP_NAME", "")
	closed := 0
	app := New(Options{Services: Services(func(rt Runtime) (*appServices, error) {
		rt.OnShutdown(func(context.Context) error { closed++; return nil })
		name, err := env.Require("SHOP_NAME")
		return &appServices{Name: name}, err
	})})
	if err := app.prepare(); err == nil || !strings.Contains(err.Error(), "SHOP_NAME") {
		t.Fatalf("startup error = %v", err)
	}
	if closed != 1 || app.kernel.Scope != nil {
		t.Fatalf("cleanup calls = %d", closed)
	}
}
