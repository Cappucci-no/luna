package luna

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/log"
	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(nopWriter{}, nil)))
	os.Exit(m.Run())
}

type nopWriter struct{}

func (nopWriter) Write(data []byte) (int, error) { return len(data), nil }

func TestConfigLogBuildsLogger(t *testing.T) {
	for _, test := range []struct{ name, format, want string }{
		{"text", "text", "tenant=acme"},
		{"default", "", "tenant=acme"},
		{"json", "json", `"tenant":"acme"`},
		{"pretty", "pretty", "tenant=acme"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer

			logger, err := LogConfig{Level: slog.LevelDebug, Format: test.format}.logger(&out)
			if err != nil {
				t.Fatal(err)
			}
			if !logger.Enabled(context.Background(), slog.LevelDebug) {
				t.Fatal("configured level not applied")
			}

			logger = slog.New(log.Handler(logger.Handler()))
			logger.DebugContext(log.With(context.Background(), "tenant", "acme"), "Order placed.", "order", 42)

			if logged := out.String(); !strings.Contains(logged, test.want) {
				t.Errorf("logged %q, want it to contain %q", logged, test.want)
			}
		})
	}
}

func TestOptionsLoggerOverridesConfigLog(t *testing.T) {
	var out bytes.Buffer

	options := Options{}
	options.Logger = slog.New(slog.NewTextHandler(&out, nil))

	options.Configure = func(c *Config) { c.Log.Format = "xml" }
	app := New(options)

	if err := app.prepare(); err != nil {
		t.Fatalf("Config.Log was consulted: %v", err)
	}
	if app.Logger().Enabled(context.Background(), slog.LevelInfo) != true {
		t.Fatal("supplied logger was replaced")
	}

	app.Logger().InfoContext(log.With(context.Background(), "tenant", "acme"), "Order placed.")
	if !strings.Contains(out.String(), "tenant=acme") {
		t.Errorf("logged %q, want the supplied handler", out.String())
	}
}

func TestRequestAttributesReachFrameworkLog(t *testing.T) {
	var out bytes.Buffer

	logger, err := LogConfig{Level: slog.LevelDebug}.logger(&out)
	if err != nil {
		t.Fatal(err)
	}

	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })

	options := Options{}
	options.Logger = logger
	options.Middleware = func(m *rest.Chain) {
		m.Append(func(c *rest.Context, next rest.Handler) error {
			c.Req.SetContext(log.With(c.Req.Context(), "tenant", "acme"))

			return next(c)
		})
	}

	app := New(options)
	app.Get("/boom", func(*rest.Context) error { return errors.New("kaput") })

	response := serve(t, app, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status: %d", response.Code)
	}

	logged := out.String()
	for _, want := range []string{"tenant=acme", "error=kaput", "path=/boom"} {
		if !strings.Contains(logged, want) {
			t.Errorf("logged %q, want it to contain %q", logged, want)
		}
	}
}

func TestUnsupportedLogFormatBlocksServe(t *testing.T) {
	options := Options{}
	options.Configure = func(c *Config) { c.Log.Format = "xml" }
	app := New(options)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	if err := app.Serve(context.Background(), listener); err == nil ||
		!strings.Contains(err.Error(), "unsupported log format") {
		t.Fatalf("serve error: %v", err)
	}
}

func TestDefaultConfigPinsApplicationSettings(t *testing.T) {
	config := DefaultConfig()

	if config.App.Name == "" || config.App.Env == "" {
		t.Fatalf("application identity: %+v", config.App)
	}
	if config.Server.Port != 8080 || config.Server.MaxConnections != 8192 {
		t.Fatalf("server socket: %+v", config.Server)
	}
	if config.REST.Limits.Files != 20 || config.REST.Limits.Fields != 1000 {
		t.Fatalf("server form limits: %+v", config.Server)
	}
	if config.REST.BodyTimeout != 60*time.Second || config.Server.ShutdownTimeout != 10*time.Second {
		t.Fatalf("server timeouts: %+v", config.Server)
	}
	if config.Log.Level != slog.LevelInfo || config.Log.Format != "text" {
		t.Fatalf("logging: %+v", config.Log)
	}
}

func TestServerConfigAddr(t *testing.T) {
	for _, test := range []struct {
		name string
		host string
		port int
		want string
	}{
		{"any interface", "", 8080, ":8080"},
		{"ipv4", "127.0.0.1", 8099, "127.0.0.1:8099"},
		{"ipv6", "::1", 0, "[::1]:0"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := ServerConfig{Host: test.host, Port: test.port}.addr()
			if got != test.want {
				t.Fatalf("addr() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestServerConfigValidate(t *testing.T) {
	if err := DefaultConfig().Server.validate(); err != nil {
		t.Fatalf("defaults rejected: %v", err)
	}

	for _, test := range []struct {
		name   string
		change func(*ServerConfig)
	}{
		{"port above range", func(c *ServerConfig) { c.Port = 70000 }},
		{"negative port", func(c *ServerConfig) { c.Port = -1 }},
		{"negative shutdown timeout", func(c *ServerConfig) { c.ShutdownTimeout = -time.Second }},
		{"negative connections", func(c *ServerConfig) { c.MaxConnections = -1 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := DefaultConfig().Server
			test.change(&config)

			if err := config.validate(); err == nil {
				t.Fatal("invalid settings were accepted")
			}
		})
	}
}

func TestAppUsesRESTSettings(t *testing.T) {
	options := Options{}
	options.Configure = func(c *Config) {
		c.REST.Limits.Fields = 7
		c.REST.Limits.Files = 3
		c.REST.BodyTimeout = 5 * time.Second
	}

	app := New(options)
	request := app.kernel.Config
	if request.Limits.Fields != 7 || request.Limits.Files != 3 {
		t.Fatalf("limits = %+v", request.Limits)
	}
	if request.BodyTimeout != 5*time.Second {
		t.Fatalf("BodyTimeout = %v", request.BodyTimeout)
	}
	defaults := rest.DefaultConfig()
	if request.Timeout != defaults.Timeout || request.Limits.Body != defaults.Limits.Body ||
		request.MultipartMemory != defaults.MultipartMemory {
		t.Fatal("REST defaults were replaced instead of derived")
	}
}

func TestAccessLogIncludesRequestContextAttributes(t *testing.T) {
	var out bytes.Buffer

	options := Options{}
	options.Configure = func(c *Config) {
		c.App.Name = "orders"
		c.App.Env = "local"
	}
	options.Logger = slog.New(slog.NewJSONHandler(&out, nil))
	options.Middleware = func(m *rest.Chain) {
		m.Append(
			middleware.RequestID(),
			func(c *rest.Context, next rest.Handler) error {
				c.Req.SetContext(log.With(c.Req.Context(), "tenant", "acme"))
				return next(c)
			},
			middleware.AccessLog(nil),
		)
	}

	app := New(options)
	logger := app.Logger()
	app.Get("/orders/{id}", func(c *rest.Context) error {
		logger.InfoContext(c.Req.Context(), "order loaded", "order", c.Req.Param("id"))
		return c.JSON(map[string]string{"id": c.Req.Param("id")}).Status(http.StatusCreated)
	})

	request := httptest.NewRequest(http.MethodGet, "/orders/42", nil)
	request.Header.Set(middleware.RequestIDHeader, "req-7")
	response := serve(t, app, request)
	if response.Code != http.StatusCreated || response.Body.String() != `{"id":"42"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if got := response.Header().Get(middleware.RequestIDHeader); got != "req-7" {
		t.Fatalf("response request ID = %q", got)
	}

	logged := out.String()
	for _, want := range []string{
		`"msg":"request completed"`,
		`"msg":"order loaded"`,
		`"level":"INFO"`,
		`"method":"GET"`,
		`"path":"/orders/42"`,
		`"status":201`,
		`"route":"/orders/{id}"`,
		`"tenant":"acme"`,
		`"request_id":"req-7"`,
		`"app":"orders"`,
	} {
		if !strings.Contains(logged, want) {
			t.Errorf("logged %q, want it to contain %q", logged, want)
		}
	}
	if got := strings.Count(logged, `"request_id":"req-7"`); got != 2 {
		t.Errorf("request_id appears %d times, want 2; logged %q", got, logged)
	}
}

func TestAppLoggerCarriesIdentity(t *testing.T) {
	var out bytes.Buffer

	options := Options{}
	options.Configure = func(c *Config) {
		c.App.Name = "orders"
		c.App.Env = "staging"
	}
	options.Logger = slog.New(slog.NewJSONHandler(&out, nil))

	New(options).Logger().Info("ready")

	logged := out.String()
	for _, want := range []string{`"app":"orders"`, `"env":"staging"`} {
		if !strings.Contains(logged, want) {
			t.Errorf("logged %q, want it to contain %q", logged, want)
		}
	}
}

func TestApplicationLoggerPreservesWrappedHandlerSources(t *testing.T) {
	var out bytes.Buffer
	supplied := slog.New(log.Handler(slog.NewJSONHandler(&out, nil), func(context.Context) []slog.Attr {
		return []slog.Attr{slog.String("service", "billing")}
	}))

	options := Options{}
	options.Configure = func(c *Config) {
		c.App.Name = "orders"
	}
	options.Logger = supplied
	options.Middleware = func(m *rest.Chain) {
		m.Append(middleware.RequestID())
	}
	app := New(options)
	app.Get("/orders", func(c *rest.Context) error {
		app.Logger().InfoContext(c.Req.Context(), "order loaded")
		return c.NoContent()
	})

	request := httptest.NewRequest(http.MethodGet, "/orders", nil)
	request.Header.Set(middleware.RequestIDHeader, "wrapped-1")
	response := serve(t, app, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d", response.Code)
	}

	logged := out.String()
	if got := strings.Count(logged, `"request_id":"wrapped-1"`); got != 1 {
		t.Errorf("request_id appears %d times in %q, want 1", got, logged)
	}
	for _, want := range []string{`"service":"billing"`, `"app":"orders"`, `"msg":"order loaded"`} {
		if !strings.Contains(logged, want) {
			t.Errorf("logged %q, want it to contain %q", logged, want)
		}
	}
}

func TestStandaloneKernelAccessLogIncludesRequestID(t *testing.T) {
	serveKernel := func(t *testing.T, kernel *rest.Kernel) {
		t.Helper()

		request := httptest.NewRequest(http.MethodGet, "/orders", nil)
		request.Header.Set(middleware.RequestIDHeader, "standalone-1")
		response := httptest.NewRecorder()
		kernel.ServeHTTP(response, request)

		if response.Code != http.StatusOK || response.Body.String() != "standalone-1" {
			t.Fatalf("response: %d %q", response.Code, response.Body.String())
		}
		if got := response.Header().Get(middleware.RequestIDHeader); got != "standalone-1" {
			t.Fatalf("request ID = %q", got)
		}
	}

	t.Run("plain logger", func(t *testing.T) {
		var out bytes.Buffer
		kernel := &rest.Kernel{
			Logger: slog.New(slog.NewJSONHandler(&out, nil)),
			Handler: rest.Handler(func(c *rest.Context) error {
				return c.Text(middleware.RequestIDFrom(c.Req.Context()))
			}).
				Through(middleware.RequestID(), middleware.AccessLog(nil)),
		}

		serveKernel(t, kernel)

		logged := out.String()
		if got := strings.Count(logged, `"request_id":"standalone-1"`); got != 1 {
			t.Errorf("request_id appears %d times in %q, want 1", got, logged)
		}
	})

	t.Run("context-aware handler", func(t *testing.T) {
		var out bytes.Buffer
		kernel := &rest.Kernel{
			Logger: slog.New(log.Handler(slog.NewJSONHandler(&out, nil), requestAttrs)),
			Handler: rest.Handler(func(c *rest.Context) error {
				c.Logger().InfoContext(c.Req.Context(), "order loaded")
				return c.Text(middleware.RequestIDFrom(c.Req.Context()))
			}).Through(middleware.RequestID(), middleware.AccessLog(nil)),
		}

		serveKernel(t, kernel)

		logged := out.String()
		for _, want := range []string{`"msg":"request completed"`, `"msg":"order loaded"`} {
			if !strings.Contains(logged, want) {
				t.Errorf("logged %q, want it to contain %q", logged, want)
			}
		}
		if got := strings.Count(logged, `"request_id":"standalone-1"`); got != 2 {
			t.Errorf("request_id appears %d times in %q, want 2", got, logged)
		}
	})
}

func TestConfigIsApplicationLocal(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("SERVER_PORT=1234"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_DEBUG", "invalid")
	first := New(Options{Configure: func(c *Config) { c.Server.Port = 9000 }})
	second := New()
	if first.Config().Server.Port != 9000 || second.Config() != DefaultConfig() {
		t.Fatal("application settings leaked")
	}
	if err := second.prepare(); err != nil {
		t.Fatal(err)
	}
}
