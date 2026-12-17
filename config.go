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

	MaxFileUploads int

	MaxInputVars int

	BodyTimeout time.Duration
}

func (c ServerConfig) addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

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

type LogConfig struct {
	Level slog.Level

	Format string

	Access rest.AccessLog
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

func (c Config) restConfig() rest.Config {
	config := rest.DefaultConfig()
	config.BodyTimeout = c.Server.BodyTimeout
	config.Limits.Fields = c.Server.MaxInputVars
	config.Limits.Files = c.Server.MaxFileUploads
	config.AccessLog = c.Log.Access

	return config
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
