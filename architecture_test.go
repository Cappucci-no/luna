package luna

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

func TestNewDefersRouteCompilationAndServiceBuilds(t *testing.T) {
	var builds atomic.Int32
	app := New(Options{Services: BuildServices(func(Runtime) (*appServices, error) {
		builds.Add(1)
		return &appServices{Name: "ready"}, nil
	})})

	// Declarations remain possible after New: neither startup responsibility
	// has run yet.
	app.Get("/after-new", func(c *rest.Context) error { return c.Text("ok") })
	if builds.Load() != 0 {
		t.Fatalf("New built services %d times", builds.Load())
	}
	if app.kernel.Handler != nil {
		t.Fatal("New compiled routes before routes were complete")
	}

	if err := app.prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if builds.Load() != 1 {
		t.Fatalf("builds = %d, want 1", builds.Load())
	}
	if app.kernel.Handler == nil {
		t.Fatal("prepare did not assemble the kernel handler")
	}
	if err := app.prepare(); err != nil {
		t.Fatalf("repeated prepare: %v", err)
	}
	if builds.Load() != 1 {
		t.Fatalf("repeated prepare rebuilt services: %d", builds.Load())
	}

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/after-new", nil))
	if response.Code != http.StatusOK || response.Body.String() != "ok" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}

	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatal("route registration after prepare did not panic")
		}
	}()
	app.Get("/too-late", func(c *rest.Context) error { return c.NoContent() })
}

func TestRouteCompilationFailureIsReturnedAndSkipsServiceBuild(t *testing.T) {
	var builds atomic.Int32
	app := New(Options{Services: BuildServices(func(Runtime) (*appServices, error) {
		builds.Add(1)
		return &appServices{Name: "unused"}, nil
	})})
	app.Get("/duplicate", func(c *rest.Context) error { return c.Text("first") })
	app.Get("/duplicate", func(c *rest.Context) error { return c.Text("second") })

	err := app.Run("127.0.0.1:0")
	if err == nil || !strings.Contains(err.Error(), "route compilation failed") {
		t.Fatalf("Run error = %v, want route compilation failure", err)
	}
	if builds.Load() != 0 {
		t.Fatalf("services were built %d times for an invalid route table", builds.Load())
	}

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/duplicate", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("ServeHTTP after startup failure = %d %q", response.Code, response.Body.String())
	}
	if err := app.Run("127.0.0.1:0"); err == nil {
		t.Fatal("repeated Run forgot the startup failure")
	}
}

func TestInvalidProxyConfigurationIsAStartupError(t *testing.T) {
	app := New(Options{Middleware: func(m *Middleware) {
		m.Proxies = []string{"not-a-cidr-or-ip"}
	}})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	if err := app.Run("127.0.0.1:0"); err == nil || !strings.Contains(err.Error(), "proxy") {
		t.Fatalf("Run error = %v, want proxy configuration error", err)
	}
}

func TestFailedStartupReleasesHooksRegisteredByPartialServiceBuild(t *testing.T) {
	sentinel := errors.New("database unavailable")
	hookErr := errors.New("connection close failed")
	var hooks atomic.Int32
	app := New(Options{Services: BuildServices(func(runtime Runtime) (*appServices, error) {
		runtime.OnShutdown(func(context.Context) error {
			hooks.Add(1)
			return hookErr
		})

		return nil, sentinel
	})})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	err := app.Run("127.0.0.1:0")
	if !errors.Is(err, sentinel) || !errors.Is(err, hookErr) {
		t.Fatalf("Run error = %v, want both build and cleanup failures", err)
	}
	if hooks.Load() != 1 {
		t.Fatalf("cleanup hooks ran %d times, want 1", hooks.Load())
	}
}

func TestListenFailureReleasesServicesBuiltDuringStartup(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	occupied := listen(t)
	var hooks atomic.Int32
	app := New(Options{
		Logger: slog.New(slog.NewJSONHandler(nopWriter{}, nil)),
		Services: BuildServices(func(runtime Runtime) (*appServices, error) {
			runtime.OnShutdown(func(context.Context) error {
				hooks.Add(1)
				return nil
			})

			return &appServices{Name: "startup"}, nil
		}),
	})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	if err := app.Run(occupied.Addr().String()); err == nil {
		t.Fatal("Run succeeded on an occupied address")
	}
	if hooks.Load() != 1 {
		t.Fatalf("cleanup hooks ran %d times, want 1", hooks.Load())
	}
}

func TestMiddlewareProxiesReachKernelClientIP(t *testing.T) {
	app := New(Options{Middleware: func(m *Middleware) {
		m.Proxies = []string{"127.0.0.0/8"}
	}})
	app.Get("/ip", func(c *rest.Context) error { return c.Text(c.Req.ClientIP()) })

	request := httptest.NewRequest(http.MethodGet, "/ip", nil)
	request.RemoteAddr = "127.0.0.1:43210"
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	response := serve(t, app, request)
	if response.Code != http.StatusOK || response.Body.String() != "203.0.113.9" {
		t.Fatalf("trusted proxy response: %d %q", response.Code, response.Body.String())
	}

	untrusted := New()
	untrusted.Get("/ip", func(c *rest.Context) error { return c.Text(c.Req.ClientIP()) })
	request = httptest.NewRequest(http.MethodGet, "/ip", nil)
	request.RemoteAddr = "198.51.100.10:43210"
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	response = serve(t, untrusted, request)
	if response.Code != http.StatusOK || response.Body.String() != "198.51.100.10" {
		t.Fatalf("untrusted proxy response: %d %q", response.Code, response.Body.String())
	}
}

func TestErrorsOptionReportHookReceivesBusinessError(t *testing.T) {
	businessErr := errors.New("inventory unavailable")
	var (
		reports  atomic.Int32
		reported error
	)
	app := New(Options{Errors: func(e *rest.Errors) {
		e.Report = func(_ context.Context, err error) {
			reports.Add(1)
			reported = err
		}
	}})
	app.Get("/", func(c *rest.Context) error { return businessErr })

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusInternalServerError ||
		response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if reports.Load() != 1 || !errors.Is(reported, businessErr) {
		t.Fatalf("reports = %d, error = %v", reports.Load(), reported)
	}
}

func TestConcurrentFirstRequestsPrepareOnceAndShareServices(t *testing.T) {
	var builds atomic.Int32
	app := New(Options{Services: BuildServices(func(Runtime) (*appServices, error) {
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
	if builds.Load() != 0 {
		t.Fatal("New built services eagerly")
	}

	const requests = 64
	var wg sync.WaitGroup
	wg.Add(requests)
	failures := make(chan string, requests)
	for range requests {
		go func() {
			defer wg.Done()
			response := httptest.NewRecorder()
			app.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/services", nil))
			if response.Code != http.StatusOK || response.Body.String() != "shared" {
				failures <- response.Body.String()
			}
		}()
	}
	wg.Wait()
	close(failures)

	for body := range failures {
		t.Errorf("request failed with body %q", body)
	}
	if builds.Load() != 1 {
		t.Fatalf("services built %d times, want 1", builds.Load())
	}
}

func TestRunAddressOverridesConfiguration(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	occupied := listen(t)
	occupiedAddr := occupied.Addr().(*net.TCPAddr)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	overrideAddr := probe.Addr().String()
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}

	app := New(Options{
		Configure: func(c *Config) {
			c.Server.Host = "127.0.0.1"
			c.Server.Port = occupiedAddr.Port
			c.Server.ShutdownTimeout = time.Second
		},
		Logger: slog.New(slog.NewJSONHandler(nopWriter{}, nil)),
	})
	app.Get("/health", func(c *rest.Context) error { return c.Text("ok") })

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.RunContext(ctx, overrideAddr) }()

	client := &http.Client{Timeout: 100 * time.Millisecond}
	deadline := time.Now().Add(3 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("RunContext exited before serving: %v", err)
		default:
		}

		response, err := client.Get("http://" + overrideAddr + "/health")
		if err == nil {
			body, _ := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK && string(body) == "ok" {
				ready = true
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !ready {
		cancel()
		t.Fatal("server did not become ready on the address override")
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunContext: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunContext did not stop after cancellation")
	}
}

func TestWithoutServicesSkipsScope(t *testing.T) {
	app := New()
	if err := app.prepare(); err != nil {
		t.Fatal(err)
	}
	if app.kernel.Scope != nil {
		t.Fatal("installed an unused request scope")
	}
}

// Check production dependencies, including indirect imports, without test fixtures.
func TestComponentBoundaries(t *testing.T) {
	const module = "github.com/Cappucci-no/luna"
	for _, tc := range []struct {
		pkg     string
		allowed string
	}{
		{".", "rest log validation internal/requestid"},
		{"./rest", "validation internal/requestid"},
		{"./config", ""},
		{"./config/preset", "config"},
		{"./log", "internal/requestid"},
		{"./validation", ""},
		{"./validation/rule", "validation"},
	} {
		out, err := exec.Command("go", "list", "-f", `{{join .Deps " "}}`, tc.pkg).Output()
		if err != nil {
			t.Fatal(err)
		}

		for _, dep := range strings.Fields(string(out)) {
			if dep == module || strings.HasPrefix(dep, module+"/") && !slices.Contains(strings.Fields(tc.allowed), strings.TrimPrefix(dep, module+"/")) {
				t.Errorf("%s unexpectedly depends on %s", tc.pkg, dep)
			}
		}
	}
}
