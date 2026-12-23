package middleware

import (
	"log/slog"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

// AccessLog logs the request method, path, logical status, duration, and
// available metadata after the remaining handler returns. A nil logger uses
// c.Logger(). Register it outside middleware whose final status it should see.
//
//	chain.Append(middleware.AccessLog(logger))
func AccessLog(logger *slog.Logger) rest.Middleware {
	return func(c *rest.Context, next rest.Handler) error {
		start := time.Now()
		err := next(c)
		target := logger
		if target == nil {
			target = c.Logger()
		}
		path := c.Req.Path()
		status := c.StatusCode()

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
		target.LogAttrs(c.Req.Context(), slog.LevelInfo, "request completed", attrs...)

		return err
	}
}
