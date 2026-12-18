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

type Config struct {
	App    AppConfig
	Server ServerConfig
	REST   rest.Config
	Log    LogConfig
}

type AppConfig struct {
	Name string

	Env string

	Debug bool

	URL string
}

type ServerConfig struct {
	Host string

	Port int

	ShutdownTimeout time.Duration

	MaxConnections int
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

type LogConfig struct {
	Level slog.Level

	Format string
}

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
		REST: rest.DefaultConfig(),
		Log: LogConfig{
			Level:  slog.LevelInfo,
			Format: "text",
		},
	}
}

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
