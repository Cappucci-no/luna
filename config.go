package luna

import (
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/Cappucci-no/luna/log"
)

// Config contains the listening address, lifecycle settings and log configuration
// of an App.
type Config struct {
	Addr string `yaml:"addr"`
	// ShutdownTimeout limits automatic draining. Non-positive values do not wait.
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
	Log             LogConfig     `yaml:"log"`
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
		Addr:            ":8080",
		ShutdownTimeout: 10 * time.Second,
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
