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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/log"
	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

type nopWriter struct{}

func (nopWriter) Write(data []byte) (int, error) { return len(data), nil }

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(nopWriter{}, nil)))
	os.Exit(m.Run())
}

func TestConfigLogBuildsLogger(t *testing.T) {
	tests := []struct {
		name   string
		format string
		want   string
	}{
		{name: "text", format: "text", want: "tenant=acme"},
		{name: "default", format: "", want: "tenant=acme"},
		{name: "json", format: "json", want: `"tenant":"acme"`},
		{name: "pretty", format: "pretty", want: "tenant=acme"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			logger, err := LogConfig{Level: slog.LevelDebug, Format: test.format}.logger(&out)
			require.NoError(t, err)
			require.True(t, logger.Enabled(context.Background(), slog.LevelDebug), "configured level not applied")

			logger = slog.New(log.Handler(logger.Handler()))
			logger.DebugContext(log.With(context.Background(), "tenant", "acme"), "Order placed.", "order", 42)
			assert.Contains(t, out.String(), test.want)
		})
	}
}

func TestOptionsLoggerOverridesConfigLog(t *testing.T) {
	var out bytes.Buffer
	options := Options{Logger: slog.New(slog.NewTextHandler(&out, nil))}
	options.Configure = func(c *Config) { c.Log.Format = "xml" }
	app := New(options)

	require.NoError(t, app.prepare(), "Config.Log was consulted")
	assert.True(t, app.Logger().Enabled(context.Background(), slog.LevelInfo), "supplied logger was replaced")

	app.Logger().InfoContext(log.With(context.Background(), "tenant", "acme"), "Order placed.")
	assert.Contains(t, out.String(), "tenant=acme")
}

func TestRequestAttributesReachFrameworkLog(t *testing.T) {
	var out bytes.Buffer
	base, err := LogConfig{Level: slog.LevelDebug}.logger(&out)
	require.NoError(t, err)
	logger := slog.New(log.Handler(base.Handler(), requestAttrs))

	mux := rest.New(rest.Options{
		Middleware: []rest.Middleware{
			middleware.RequestID(),
			func(c *rest.Context, next rest.Handler) error {
				c.Req.SetContext(log.With(c.Req.Context(), "tenant", "acme"))
				return next(c)
			},
			middleware.Logger(middleware.LoggerConfig{Logger: logger}),
			middleware.Errors(func(*rest.Errors) {}),
		},
	})
	app := New(Options{Rest: mux})
	app.Get("/boom", func(*rest.Context) error { return errors.New("kaput") })

	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	req.Header.Set(middleware.RequestIDHeader, "failed-1")
	resp := serve(t, app, req)
	require.Equal(t, http.StatusInternalServerError, resp.Code)

	logged := out.String()
	for _, want := range []string{
		"tenant=acme",
		`msg="request completed"`,
		"path=/boom",
		"status=500",
		"request_id=failed-1",
	} {
		assert.Contains(t, logged, want)
	}
}

func TestUnsupportedLogFormatBlocksServe(t *testing.T) {
	options := Options{}
	options.Configure = func(c *Config) { c.Log.Format = "xml" }
	app := New(options)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	err = app.Serve(context.Background(), listener)
	require.Error(t, err)
	assert.ErrorContains(t, err, "unsupported log format")
}

func TestDefaultConfigPinsApplicationSettings(t *testing.T) {
	cfg := DefaultConfig()

	assert.NotEmpty(t, cfg.App.Name)
	assert.NotEmpty(t, cfg.App.Env)
	assert.Equal(t, 8080, cfg.Server.Port)
	assert.Equal(t, 8192, cfg.Server.MaxConnections)
	assert.Equal(t, 10*time.Second, cfg.Server.ShutdownTimeout)
	assert.Equal(t, slog.LevelInfo, cfg.Log.Level)
	assert.Equal(t, "text", cfg.Log.Format)
}

func TestServerConfigAddr(t *testing.T) {
	tests := []struct {
		name string
		host string
		port int
		want string
	}{
		{name: "any interface", host: "", port: 8080, want: ":8080"},
		{name: "ipv4", host: "127.0.0.1", port: 8099, want: "127.0.0.1:8099"},
		{name: "ipv6", host: "::1", port: 0, want: "[::1]:0"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := ServerConfig{Host: test.host, Port: test.port}.addr()
			assert.Equal(t, test.want, got)
		})
	}
}

func TestServerConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		change  func(*ServerConfig)
		wantErr bool
	}{
		{name: "defaults", change: func(*ServerConfig) {}},
		{name: "port above range", change: func(c *ServerConfig) { c.Port = 70000 }, wantErr: true},
		{name: "negative port", change: func(c *ServerConfig) { c.Port = -1 }, wantErr: true},
		{name: "negative shutdown timeout", change: func(c *ServerConfig) { c.ShutdownTimeout = -time.Second }, wantErr: true},
		{name: "negative connections", change: func(c *ServerConfig) { c.MaxConnections = -1 }, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := DefaultConfig().Server
			test.change(&cfg)

			err := cfg.validate()
			if test.wantErr {
				assert.Error(t, err, "invalid settings were accepted")
				return
			}
			assert.NoError(t, err, "defaults rejected")
		})
	}
}

func TestAppUsesProvidedRESTSettings(t *testing.T) {
	mux := rest.New(rest.Options{Middleware: []rest.Middleware{
		middleware.Timeout(5 * time.Second),
	}})
	app := New(Options{Rest: mux})
	app.Post("/form", func(c *rest.Context) error {
		_, err := c.Req.FormValue("name", rest.FormOptions{MaxFields: 1})
		return err
	})

	req := httptest.NewRequest(http.MethodPost, "/form", strings.NewReader("name=luna&age=3"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp := serve(t, app, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.Code, resp.Body.String())
}

func TestAccessLogIncludesRequestContextAttributes(t *testing.T) {
	var out bytes.Buffer
	base := slog.New(slog.NewJSONHandler(&out, nil)).With("app", "orders")
	logger := slog.New(log.Handler(base.Handler(), requestAttrs))
	mux := rest.New(rest.Options{Middleware: []rest.Middleware{
		middleware.RequestID(),
		func(c *rest.Context, next rest.Handler) error {
			c.Req.SetContext(log.With(c.Req.Context(), "tenant", "acme"))
			return next(c)
		},
		middleware.Logger(middleware.LoggerConfig{Logger: logger}),
	}})
	app := New(Options{Logger: logger, Rest: mux})
	app.Get("/orders/{id}", func(c *rest.Context) error {
		logger.InfoContext(c.Req.Context(), "order loaded", "order", c.Req.Param("id"))
		return c.JSON(map[string]string{"id": c.Req.Param("id")}).Status(http.StatusCreated)
	})

	req := httptest.NewRequest(http.MethodGet, "/orders/42", nil)
	req.Header.Set(middleware.RequestIDHeader, "req-7")
	resp := serve(t, app, req)
	require.Equal(t, http.StatusCreated, resp.Code)
	assert.Equal(t, `{"id":"42"}`, resp.Body.String())
	assert.Equal(t, "req-7", resp.Header().Get(middleware.RequestIDHeader))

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
		assert.Contains(t, logged, want)
	}
	assert.Equal(t, 2, strings.Count(logged, `"request_id":"req-7"`), logged)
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
		assert.Contains(t, logged, want)
	}
}

func TestApplicationLoggerPreservesWrappedHandlerSources(t *testing.T) {
	var out bytes.Buffer
	supplied := slog.New(log.Handler(slog.NewJSONHandler(&out, nil), func(context.Context) []slog.Attr {
		return []slog.Attr{slog.String("service", "billing")}
	}))
	options := Options{
		Configure: func(c *Config) { c.App.Name = "orders" },
		Logger:    supplied,
		Rest:      rest.New(rest.Options{Middleware: []rest.Middleware{middleware.RequestID()}}),
	}
	app := New(options)
	app.Get("/orders", func(c *rest.Context) error {
		app.Logger().InfoContext(c.Req.Context(), "order loaded")
		return c.NoContent()
	})

	req := httptest.NewRequest(http.MethodGet, "/orders", nil)
	req.Header.Set(middleware.RequestIDHeader, "wrapped-1")
	resp := serve(t, app, req)
	require.Equal(t, http.StatusNoContent, resp.Code)

	logged := out.String()
	assert.Equal(t, 1, strings.Count(logged, `"request_id":"wrapped-1"`), logged)
	for _, want := range []string{`"service":"billing"`, `"app":"orders"`, `"msg":"order loaded"`} {
		assert.Contains(t, logged, want)
	}
}

func TestConfigIsApplicationLocal(t *testing.T) {
	t.Chdir(t.TempDir())
	err := os.WriteFile(".env", []byte("SERVER_PORT=1234"), 0600)
	require.NoError(t, err)
	t.Setenv("APP_DEBUG", "invalid")

	first := New(Options{Configure: func(c *Config) { c.Server.Port = 9000 }})
	second := New()
	assert.Equal(t, 9000, first.Config().Server.Port)
	assert.Equal(t, DefaultConfig(), second.Config())
	require.NoError(t, second.prepare())
}
