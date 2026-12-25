package main

import (
	"log/slog"

	"github.com/Cappucci-no/luna"
	"github.com/Cappucci-no/luna/config/env"
)

func configure(c *luna.Config) {
	c.App.Name = env.String("APP_NAME", c.App.Name)
	c.App.Env = env.String("APP_ENV", "local")
	c.App.Debug = env.Bool("APP_DEBUG", c.App.Debug)
	c.App.URL = env.String("APP_URL", c.App.URL)

	c.Server.Host = env.String("SERVER_HOST", c.Server.Host)
	c.Server.Port = env.Int("SERVER_PORT", 8888)
	c.Server.ShutdownTimeout = env.Duration("SERVER_SHUTDOWN_TIMEOUT", c.Server.ShutdownTimeout)
	c.Server.MaxConnections = env.Int("SERVER_MAX_CONNECTIONS", c.Server.MaxConnections)

	c.Log.Format = env.String("LOG_FORMAT", "pretty")
	c.Log.Level = logLevel("LOG_LEVEL", c.Log.Level)
}

func logLevel(key string, fallback slog.Level) slog.Level {
	level, err := env.Value(key, fallback, func(s string) (slog.Level, error) {
		var parsed slog.Level
		err := parsed.UnmarshalText([]byte(s))
		return parsed, err
	})
	if err != nil {
		panic(err)
	}

	return level
}
