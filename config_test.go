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
)

// TestMain silences the process logger: Luna writes through slog.Default, so a
// test that does not capture output would otherwise reach stderr.
func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(nopWriter{}, nil)))
	os.Exit(m.Run())
}

// nopWriter drops logger output without allocating a reader.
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

			// The handler attaches the attributes the request carries, so a record
			// written with a context logs them whatever the format.
			logger.DebugContext(log.With(context.Background(), "tenant", "acme"), "Order placed.", "order", 42)

			if logged := out.String(); !strings.Contains(logged, test.want) {
				t.Errorf("logged %q, want it to contain %q", logged, test.want)
			}
		})
	}
}

func TestOptionsLoggerOverridesConfigLog(t *testing.T) {
	var out bytes.Buffer

	options := applicationOptions()
	options.Logger = slog.New(slog.NewTextHandler(&out, nil))
	// An invalid format proves Config.Log is not consulted at all.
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

// TestRequestAttributesReachFrameworkLog proves the framework's own records read
// the attributes middleware attaches, not just the handler's.
func TestRequestAttributesReachFrameworkLog(t *testing.T) {
	var out bytes.Buffer

	// The logger Config.Log builds, writing to a buffer instead of stderr, is the
	// one Run would install as slog.Default.
	logger, err := LogConfig{Level: slog.LevelDebug}.logger(&out)
	if err != nil {
		t.Fatal(err)
	}

	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })

	options := applicationOptions()
	options.Logger = logger
	options.Middleware = func(chain *rest.Chain) {
		chain.Append(func(c *rest.Context, next rest.Handler) error {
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
	options := applicationOptions()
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
	if config.Server.MaxFileUploads != 20 || config.Server.MaxInputVars != 1000 {
		t.Fatalf("server form limits: %+v", config.Server)
	}
	if config.Server.BodyTimeout != 60*time.Second || config.Server.ShutdownTimeout != 10*time.Second {
		t.Fatalf("server timeouts: %+v", config.Server)
	}
	if config.Log.Level != slog.LevelInfo || config.Log.Format != "text" || config.Log.Access.Enabled {
		t.Fatalf("logging: %+v", config.Log)
	}
}

// TestServerConfigAddr proves the address is built for net.Listen, IPv6 included.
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

// TestServerConfigValidate proves a setting net.Listen or the request core cannot
// honour is rejected instead of being applied as something else.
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
		{"negative body timeout", func(c *ServerConfig) { c.BodyTimeout = -time.Second }},
		{"negative connections", func(c *ServerConfig) { c.MaxConnections = -1 }},
		{"limits below no limit", func(c *ServerConfig) { c.MaxInputVars = int(rest.NoLimit) - 1 }},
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

// TestRestConfigDerivesServerSettings proves the server owns the facts it states
// and REST keeps its own defaults for everything else.
func TestRestConfigDerivesServerSettings(t *testing.T) {
	config := DefaultConfig()
	config.Server.MaxInputVars = 7
	config.Server.MaxFileUploads = 3
	config.Server.BodyTimeout = 5 * time.Second
	config.Log.Access = rest.AccessLog{Enabled: true, SkipPaths: []string{"/health"}}

	request := config.restConfig()
	if request.Limits.Fields != 7 || request.Limits.Files != 3 {
		t.Fatalf("limits = %+v", request.Limits)
	}
	if request.BodyTimeout != 5*time.Second {
		t.Fatalf("BodyTimeout = %v", request.BodyTimeout)
	}
	if !request.AccessLog.Enabled || request.AccessLog.SkipPaths[0] != "/health" {
		t.Fatalf("access log = %+v", request.AccessLog)
	}

	defaults := rest.DefaultConfig()
	if request.Timeout != defaults.Timeout || request.Limits.Body != defaults.Limits.Body ||
		request.MultipartMemory != defaults.MultipartMemory {
		t.Fatal("REST defaults were replaced instead of derived")
	}
}

// TestAppLoggerCarriesIdentity proves the application metadata reaches every line
// without the caller adding it per record.
func TestAppLoggerCarriesIdentity(t *testing.T) {
	var out bytes.Buffer

	options := applicationOptions()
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
