package luna

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"time"

	"github.com/Cappucci-no/luna/log"
	"github.com/Cappucci-no/luna/rest"
)

// Config holds the application settings: what the application is, how it listens,
// and how it logs. Request policy is derived from Server once, at construction, so
// an application has one config callback and one place where a limit is stated.
type Config struct {
	App    AppConfig
	Server ServerConfig
	Log    LogConfig
}

// AppConfig carries the application's identity and deployment metadata. It has no
// framework behaviour: modules and handlers read it through App.Config, the way a
// controller reads its own configuration.
type AppConfig struct {
	// Name identifies the application in its logs.
	Name string
	// Env is the deployment environment, such as "local" or "production".
	Env string
	// Debug reports whether verbose diagnostics are wanted.
	Debug bool
	// URL is the application's public base URL.
	URL string
}

// ServerConfig holds the listening socket and the limits that bound a request
// before the REST core runs a handler.
type ServerConfig struct {
	// Host is the interface to bind, empty for every interface.
	Host string
	// Port is the TCP port to bind. Zero asks the kernel for a free port.
	Port int
	// ShutdownTimeout limits automatic draining. Non-positive values do not wait.
	ShutdownTimeout time.Duration
	// MaxConnections caps concurrently served connections. Zero disables the cap.
	MaxConnections int
	// MaxFileUploads caps the number of uploaded files in one request.
	MaxFileUploads int
	// MaxInputVars caps the number of form fields in one request.
	MaxInputVars int
	// BodyTimeout bounds reading a request body. Zero disables it.
	BodyTimeout time.Duration
}

// addr is the address net.Listen receives. net.JoinHostPort keeps an IPv6 host
// bracketed, so the value is valid wherever the application runs.
func (c ServerConfig) addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// validate rejects settings a socket or the request core cannot honour: a port out
// of range, a negative duration that would disable a bound the caller meant to set,
// or a limit below rest.NoLimit, which is a typo rather than a policy.
func (c ServerConfig) validate() error {
	if c.Port < 0 || c.Port > 65535 {
		return fmt.Errorf("luna: server port %d is out of range", c.Port)
	}
	for name, value := range map[string]time.Duration{
		"shutdown timeout": c.ShutdownTimeout,
		"body timeout":     c.BodyTimeout,
	} {
		if value < 0 {
			return fmt.Errorf("luna: server %s must not be negative", name)
		}
	}
	if c.MaxConnections < 0 {
		return fmt.Errorf("luna: server max connections must not be negative")
	}
	if int64(c.MaxFileUploads) < rest.NoLimit || int64(c.MaxInputVars) < rest.NoLimit {
		return fmt.Errorf("luna: server form limits must not be below rest.NoLimit")
	}

	return nil
}

// LogConfig selects the logger the application installs for the whole process and
// the access log the REST core writes through it. Logging belongs to the
// application, so every Luna module writes through the standard library's
// log/slog instead of carrying its own logger.
type LogConfig struct {
	// Level is the minimum level the logger records.
	Level slog.Level
	// Format is "text" (also the zero value), "json", or "pretty" for a terminal.
	Format string
	// Access records one line per completed request.
	Access rest.AccessLog
}

// DefaultConfig returns the default application settings.
func DefaultConfig() Config {
	return Config{
		App: AppConfig{
			Name: "luna",
			Env:  "production",
		},
		Server: ServerConfig{
			Port:            8080,
			ShutdownTimeout: 10 * time.Second,
			MaxConnections:  8192,
			MaxFileUploads:  20,
			MaxInputVars:    1000,
			BodyTimeout:     60 * time.Second,
		},
		Log: LogConfig{
			Level:  slog.LevelInfo,
			Format: "text",
		},
	}
}

// restConfig derives the request policy the REST core applies. REST's own defaults
// stay the single owner of the settings the server does not state, so a value
// exists in one place only.
func (c Config) restConfig() rest.Config {
	config := rest.DefaultConfig()
	config.BodyTimeout = c.Server.BodyTimeout
	config.Limits.Fields = c.Server.MaxInputVars
	config.Limits.Files = c.Server.MaxFileUploads
	config.AccessLog = c.Log.Access

	return config
}

// logger builds the process logger described by the configuration, writing to
// out. Its handler attaches the attributes a request carries through package log
// to every record, and the application's identity to every line.
func (logConfig LogConfig) logger(out io.Writer) (*slog.Logger, error) {
	options := &slog.HandlerOptions{Level: logConfig.Level}

	switch logConfig.Format {
	case "", "text":
		return slog.New(log.Handler(slog.NewTextHandler(out, options))), nil
	case "json":
		return slog.New(log.Handler(slog.NewJSONHandler(out, options))), nil
	case "pretty":
		return slog.New(log.Handler(log.Pretty(out, options))), nil
	default:
		return nil, fmt.Errorf("luna: unsupported log format %q", logConfig.Format)
	}
}
