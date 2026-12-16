package luna

import (
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/Cappucci-no/luna/log"
	"github.com/Cappucci-no/luna/rest"
)

// Config holds the application settings: the server, the request policy the REST
// core applies, and logging. Request policy lives in HTTP, so an application has
// one config callback instead of one per module.
type Config struct {
	Server ServerConfig `yaml:"server"`
	HTTP   rest.Config  `yaml:"http"`
	Log    LogConfig    `yaml:"log"`
}

// ServerConfig holds the listening address and the lifecycle settings of an App.
type ServerConfig struct {
	// Addr is what net.Listen receives, such as ":8080" or "127.0.0.1:0".
	Addr string `yaml:"addr"`
	// ShutdownTimeout limits automatic draining. Non-positive values do not wait.
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

// LogConfig selects the logger the application installs for the whole process.
// Logging belongs to the application, so every Luna module writes through the
// standard library's log/slog instead of carrying its own logger.
type LogConfig struct {
	// Level is the minimum level the logger records.
	Level slog.Level `yaml:"level"`
	// Format is "text" (also the zero value), "json", or "pretty" for a terminal.
	Format string `yaml:"format"`
}

// DefaultConfig returns the default application settings.
func DefaultConfig() Config {
	return Config{
		Server: ServerConfig{
			Addr:            ":8080",
			ShutdownTimeout: 10 * time.Second,
		},
		HTTP: rest.DefaultConfig(),
		Log: LogConfig{
			Level:  slog.LevelInfo,
			Format: "text",
		},
	}
}

// logger builds the process logger described by the configuration, writing to
// out. Its handler attaches the attributes a request carries through package log
// to every record.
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
