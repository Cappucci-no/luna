package main

import (
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/Cappucci-no/luna"
	"github.com/Cappucci-no/luna/rest"
)

func TestOptionsEnv(t *testing.T) {
	for key, value := range map[string]string{
		"APP_NAME": "shop", "APP_ENV": "local", "APP_DEBUG": "yes", "APP_URL": "https://example.test",
		"SERVER_HOST": "localhost", "SERVER_PORT": "8081", "SERVER_SHUTDOWN_TIMEOUT": "8",
		"SERVER_BODY_TIMEOUT": "750ms", "SERVER_MAX_CONNECTIONS": "0",
		"REST_TIMEOUT": "3s", "REST_REQUEST_ID": "on", "REST_ACCESS_LOG": "true",
		"REST_ACCESS_LOG_LEVEL": "warn", "REST_DISALLOW_UNKNOWN_JSON_FIELDS": "false",
		"REST_MULTIPART_MEMORY": "1048576", "REST_MAX_BODY_BYTES": "4294967296",
		"REST_MAX_UPLOAD_BYTES": "-1", "SERVER_MAX_FILE_UPLOADS": "4", "SERVER_MAX_INPUT_VARS": "5",
		"LOG_LEVEL": "debug", "LOG_FORMAT": "json", "DB_PORT": "not-used",
	} {
		t.Setenv(key, value)
	}
	app := luna.New(options())
	want := luna.DefaultConfig()
	want.App = luna.AppConfig{Name: "shop", Env: "local", Debug: true, URL: "https://example.test"}
	want.Server = luna.ServerConfig{Host: "localhost", Port: 8081, ShutdownTimeout: 8 * time.Second}
	want.Log = luna.LogConfig{Format: "json", Level: slog.LevelDebug}
	want.REST = rest.Config{Timeout: 3 * time.Second, BodyTimeout: 750 * time.Millisecond, RequestID: true, AccessLog: true, AccessLogLevel: slog.LevelWarn, MultipartMemory: 1 << 20, Limits: rest.Limits{Body: 1 << 32, Uploads: -1, Files: 4, Fields: 5}}
	if got := app.Config(); got != want {
		t.Fatalf("config = %+v, want %+v", got, want)
	}
}

func TestConfigureFailsOnFirstInvalidSetting(t *testing.T) {
	t.Setenv("APP_DEBUG", "private-value")
	t.Setenv("SERVER_PORT", "bad")
	defer func() {
		if got := fmt.Sprint(recover()); got != "env: invalid value for APP_DEBUG" {
			t.Fatalf("unexpected panic: %s", got)
		}
	}()
	luna.New(options())
}
