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

	r := &c.REST
	r.Timeout = env.Duration("REST_TIMEOUT", r.Timeout)
	r.BodyTimeout = env.Duration("SERVER_BODY_TIMEOUT", r.BodyTimeout)
	r.RequestID = env.Bool("REST_REQUEST_ID", true)
	r.AccessLog = env.Bool("REST_ACCESS_LOG", true)
	r.AccessLogLevel = logLevel("REST_ACCESS_LOG_LEVEL", r.AccessLogLevel)
	r.DisallowUnknownJSONFields = env.Bool("REST_DISALLOW_UNKNOWN_JSON_FIELDS", r.DisallowUnknownJSONFields)
	r.MultipartMemory = env.Int64("REST_MULTIPART_MEMORY", r.MultipartMemory)
	r.Limits.Body = env.Int64("REST_MAX_BODY_BYTES", r.Limits.Body)
	r.Limits.Uploads = env.Int64("REST_MAX_UPLOAD_BYTES", r.Limits.Uploads)
	r.Limits.Files = env.Int("SERVER_MAX_FILE_UPLOADS", r.Limits.Files)
	r.Limits.Fields = env.Int("SERVER_MAX_INPUT_VARS", r.Limits.Fields)

	c.Log.Format = env.String("LOG_FORMAT", "pretty")
	c.Log.Level = logLevel("LOG_LEVEL", c.Log.Level)
}

func logLevel(key string, fallback slog.Level) slog.Level {
	level, err := env.Value(key, fallback, func(s string) (slog.Level, error) {
		var level slog.Level
		err := level.UnmarshalText([]byte(s))
		return level, err
	})
	if err != nil {
		panic(err)
	}
	return level
}
