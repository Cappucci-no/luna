package luna

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/Cappucci-no/luna/log"
	"github.com/Cappucci-no/luna/rest/middleware"
)

// A Config holds the application, server, and log settings.
type Config struct {
	App    AppConfig
	Server ServerConfig
	Log    LogConfig
}

// An AppConfig identifies the application and its runtime mode.
type AppConfig struct {
	Name  string
	Env   string
	Debug bool
	URL   string
}

// A ServerConfig configures the HTTP listener, connection cap, and shutdown timeout.
type ServerConfig struct {
	Host            string
	Port            int
	ShutdownTimeout time.Duration
	MaxConnections  int
}

// A LogConfig controls the application logger's level and output format.
type LogConfig struct {
	Level  slog.Level
	Format string
}

// DefaultConfig returns independent settings for a new application.
//
//	cfg := luna.DefaultConfig()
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
		},
		Log: LogConfig{
			Level:  slog.LevelInfo,
			Format: "text",
		},
	}
}

func (c ServerConfig) addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

func (c ServerConfig) validate() error {
	if c.Port < 0 || c.Port > 65535 {
		return fmt.Errorf("luna: server port %d is out of range", c.Port)
	}
	if c.ShutdownTimeout < 0 {
		return fmt.Errorf("luna: server shutdown timeout must not be negative")
	}
	if c.MaxConnections < 0 {
		return fmt.Errorf("luna: server max connections must not be negative")
	}

	return nil
}

func (c LogConfig) logger(out io.Writer) (*slog.Logger, error) {
	opts := &slog.HandlerOptions{Level: c.Level}
	var handler slog.Handler

	switch c.Format {
	case "", "text":
		handler = slog.NewTextHandler(out, opts)
	case "json":
		handler = slog.NewJSONHandler(out, opts)
	case "pretty":
		handler = log.Pretty(out, opts)
	default:
		return nil, fmt.Errorf("luna: unsupported log format %q", c.Format)
	}

	return slog.New(handler), nil
}

func buildLogger(cfg Config, logger *slog.Logger) (*slog.Logger, error) {
	var err error

	if logger == nil {
		logger, err = cfg.Log.logger(os.Stderr)
		if err != nil {
			logger = slog.Default()
		}
	}

	logger = slog.New(log.Handler(logger.Handler(), requestAttrs))

	return logger.With(
		"app", cfg.App.Name,
		"env", cfg.App.Env,
	), err
}

func requestAttrs(ctx context.Context) []slog.Attr {
	if id := middleware.RequestIDFrom(ctx); id != "" {
		return []slog.Attr{
			slog.String("request_id", id),
		}
	}

	return nil
}
