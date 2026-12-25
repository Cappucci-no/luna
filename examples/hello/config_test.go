package main

import (
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Cappucci-no/luna"
)

func TestOptionsEnv(t *testing.T) {
	for key, value := range map[string]string{
		"APP_NAME": "shop", "APP_ENV": "local", "APP_DEBUG": "yes", "APP_URL": "https://example.test",
		"SERVER_HOST": "localhost", "SERVER_PORT": "8081", "SERVER_SHUTDOWN_TIMEOUT": "8",
		"SERVER_MAX_CONNECTIONS": "0", "LOG_LEVEL": "debug", "LOG_FORMAT": "json", "DB_PORT": "not-used",
	} {
		t.Setenv(key, value)
	}
	app := luna.New(options())
	want := luna.DefaultConfig()
	want.App = luna.AppConfig{Name: "shop", Env: "local", Debug: true, URL: "https://example.test"}
	want.Server = luna.ServerConfig{Host: "localhost", Port: 8081, ShutdownTimeout: 8 * time.Second}
	want.Log = luna.LogConfig{Format: "json", Level: slog.LevelDebug}
	assert.Equal(t, want, app.Config())
}

func TestConfigureFailsOnFirstInvalidSetting(t *testing.T) {
	t.Setenv("APP_DEBUG", "private-value")
	t.Setenv("SERVER_PORT", "bad")

	assert.PanicsWithError(t, "env: invalid value for APP_DEBUG", func() {
		luna.New(options())
	})
}
