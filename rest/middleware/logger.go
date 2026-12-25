package middleware

import (
	"log/slog"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

// LoggerConfig configures access logging.
type LoggerConfig struct {
	// Logger receives completed access records. A nil Logger uses slog.Default.
	Logger *slog.Logger

	// Skip omits the access record for requests where it returns true.
	Skip func(*rest.Context) bool
}

// Logger logs the request method, path, logical status, duration, and available
// metadata after the remaining handler returns.
// Register it outside middleware whose final status it should see.
// It panics if given more than one LoggerConfig.
//
//	app := rest.New(rest.Options{Middleware: []rest.Middleware{
//		middleware.Logger(),
//		middleware.Logger(middleware.LoggerConfig{Logger: logger}),
//	}})
func Logger(options ...LoggerConfig) rest.Middleware {
	if len(options) > 1 {
		panic("middleware: Logger accepts at most one LoggerConfig")
	}

	var config LoggerConfig
	if len(options) == 1 {
		config = options[0]
	}
	logger := loggerOrDefault(config.Logger)

	return func(c *rest.Context, next rest.Handler) error {
		if config.Skip != nil && config.Skip(c) {
			return next(c)
		}

		start := time.Now()
		err := next(c)
		path := c.Req.Path()
		status := c.Resp.StatusCode()

		var storage [6]slog.Attr
		attrs := append(storage[:0],
			slog.String("method", c.Req.Method()),
			slog.String("path", path),
			slog.Int("status", status),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
		)
		if id := RequestIDFrom(c.Req.Context()); id != "" {
			attrs = append(attrs, slog.String("request_id", id))
		}
		if route := c.Route(); route != "" && route != path {
			attrs = append(attrs, slog.String("route", route))
		}
		logger.LogAttrs(c.Req.Context(), slog.LevelInfo, "request completed", attrs...)

		return err
	}
}

// loggerOrDefault returns logger, or slog.Default when logger is nil.
func loggerOrDefault(logger *slog.Logger) *slog.Logger {
	if logger == nil {
		return slog.Default()
	}

	return logger
}
