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
	options.Config = func(c *Config) { c.Log.Format = "yaml" }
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
	options.REST.Middleware = func(chain *rest.Chain) {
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
	options.Config = func(c *Config) { c.Log.Format = "yaml" }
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

func TestRunInstallsProcessLogger(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	options := applicationOptions()
	options.Config = func(c *Config) { c.Addr = "not-an-address" }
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

func TestServeLeavesProcessLogger(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	options := shutdownOptions(&lifecycleEngine{}, DefaultConfig().ShutdownTimeout)
	options.Config = func(c *Config) { c.Log.Format = "json" }
	app := New(options)
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()

	if err := app.Serve(context.Background(), listener); err != nil {
		t.Fatal(err)
	}
	if slog.Default() != previous {
		t.Fatal("Serve changed the process logger")
	}
}
