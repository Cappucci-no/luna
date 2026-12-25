package log

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var at = time.Date(2026, time.December, 15, 17, 10, 1, 0, time.UTC)

func TestPrettyRendersRows(t *testing.T) {
	stack := "goroutine 38 [running]:\nruntime/debug.Stack()\n\t/runtime/debug/stack.go:26\nrest.logRecovered(...)\n"
	tests := []struct {
		name    string
		records []slog.Record
		want    string
	}{
		{
			name: "access rows in columns",
			records: []slog.Record{
				record(slog.LevelInfo, "request completed", access("GET", "/health", 200, 0.128)...),
				record(slog.LevelWarn, "request completed", access("GET", "/users/42", 404, 0.092)...),
				record(slog.LevelError, "request completed", access("POST", "/orders", 500, 1420.5)...),
			},
			want: "17:10:01.000 INFO  GET    /health         200  128µs\n" +
				"17:10:01.000 WARN  GET    /users/42       404   92µs\n" +
				"17:10:01.000 ERROR POST   /orders         500   1.42s\n",
		},
		{
			name: "full request id on every row",
			records: []slog.Record{
				record(slog.LevelInfo, "request completed",
					append(access("GET", "/x", 200, 0.1), slog.String("request_id", "01JH8K3X7M9Q"))...),
				record(slog.LevelWarn, "request completed",
					append(access("GET", "/x", 404, 0.1), slog.String("request_id", "01JH8K3X7M9Q"))...),
				record(slog.LevelError, "request completed",
					append(access("GET", "/x", 500, 0.1), slog.String("request_id", "01JH8K3X7M9Q"))...),
			},
			want: "17:10:01.000 INFO  GET    /x" + strings.Repeat(" ", 14) + "200  100µs request_id=01JH8K3X7M9Q\n" +
				"17:10:01.000 WARN  GET    /x" + strings.Repeat(" ", 14) + "404  100µs request_id=01JH8K3X7M9Q\n" +
				"17:10:01.000 ERROR GET    /x" + strings.Repeat(" ", 14) + "500  100µs request_id=01JH8K3X7M9Q\n",
		},
		{
			name: "stack as indented block",
			records: []slog.Record{
				record(slog.LevelError, "handler panic",
					slog.String("method", "GET"),
					slog.String("path", "/v1/boom"),
					slog.Any("error", errors.New("nil pointer")),
					slog.String("stack", stack),
				),
			},
			want: "17:10:01.000 ERROR handler panic method=GET path=/v1/boom error=\"nil pointer\" stack:\n" +
				strings.Repeat(" ", 20) + "│ goroutine 38 [running]:\n" +
				strings.Repeat(" ", 20) + "│ runtime/debug.Stack()\n" +
				strings.Repeat(" ", 20) + "│ \t/runtime/debug/stack.go:26\n" +
				strings.Repeat(" ", 20) + "│ rest.logRecovered(...)\n",
		},
		{
			name: "quotes ambiguous strings",
			records: []slog.Record{
				record(slog.LevelError, "request failed",
					slog.String("error", "dial tcp: connection refused"),
					slog.String("path", "/v1/users"),
					slog.String("engine", "native"),
				),
			},
			want: "17:10:01.000 ERROR request failed error=\"dial tcp: connection refused\" path=/v1/users engine=native\n",
		},
		{
			name: "wide duration",
			records: []slog.Record{
				record(slog.LevelError, "request completed", access("GET", "/api/users/1", 503, 201.6)...),
			},
			want: "17:10:01.000 ERROR GET    /api/users/1    503 201.60ms\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := render(t, nil, test.records...)

			assert.Equal(t, test.want, got)
		})
	}
}

func TestPrettyWidensPathColumnForLongerPaths(t *testing.T) {
	got := render(t, nil,
		record(slog.LevelInfo, "request completed", access("GET", "/a", 200, 0.1)...),
		record(slog.LevelInfo, "request completed", access("GET", "/aaaaaaaaaaaaaaaaaaaaaaaa", 200, 0.1)...),
		record(slog.LevelInfo, "request completed", access("GET", "/a", 200, 0.1)...),
	)

	lines := strings.Split(strings.TrimSpace(got), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, "17:10:01.000 INFO  GET    /aaaaaaaaaaaaaaaaaaaaaaaa   200  100µs", lines[1])
	assert.Contains(t, lines[2], "/a"+strings.Repeat(" ", 26)+"200")
}

func TestPrettyRendersMessageAndAttributes(t *testing.T) {
	out := &bytes.Buffer{}
	logger := slog.New(Handler(Pretty(out, &slog.HandlerOptions{Level: slog.LevelDebug})))

	logger.Info("server started", "engine", "native", "addr", "127.0.0.1:8080")

	assert.True(t, strings.HasSuffix(out.String(), " INFO  server started engine=native addr=127.0.0.1:8080\n"), "line = %q", out.String())
}

func TestPrettyKeepsAttributesAboveGroups(t *testing.T) {
	out := &bytes.Buffer{}
	logger := slog.New(Handler(Pretty(out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	ctx := With(context.Background(), "tenant", "acme")

	logger.WithGroup("billing").InfoContext(ctx, "Charged.", "cents", 500)

	line := out.String()
	assert.Contains(t, line, "tenant=acme")
	assert.Contains(t, line, "billing.cents=500")
}

func TestPrettyFiltersLevels(t *testing.T) {
	handler := Pretty(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn})
	tests := []struct {
		name  string
		level slog.Level
		want  bool
	}{
		{
			name:  "info below configured level",
			level: slog.LevelInfo,
			want:  false,
		},
		{
			name:  "warn at configured level",
			level: slog.LevelWarn,
			want:  true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, handler.Enabled(context.Background(), test.level))
		})
	}
}

func TestPrettyColoursOnlyOnTerminals(t *testing.T) {
	assert.False(t, colorEnabled(&bytes.Buffer{}))

	t.Setenv("NO_COLOR", "1")
	assert.False(t, colorEnabled(os.Stderr))

	tests := []struct {
		name  string
		level slog.Level
		want  string
	}{
		{
			name:  "debug",
			level: slog.LevelDebug,
			want:  "\x1b[90m",
		},
		{
			name:  "info",
			level: slog.LevelInfo,
			want:  "\x1b[32m",
		},
		{
			name:  "warn",
			level: slog.LevelWarn,
			want:  "\x1b[33m",
		},
		{
			name:  "error",
			level: slog.LevelError,
			want:  "\x1b[31m",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, color(test.level))
		})
	}
}

func TestDurationString(t *testing.T) {
	tests := []struct {
		name string
		ms   float64
		want string
	}{
		{
			name: "fractional microseconds",
			ms:   0.128,
			want: "128µs",
		},
		{
			name: "rounded microseconds",
			ms:   0.092,
			want: "92µs",
		},
		{
			name: "milliseconds",
			ms:   1.42,
			want: "1.42ms",
		},
		{
			name: "near one second",
			ms:   999.5,
			want: "999.50ms",
		},
		{
			name: "seconds",
			ms:   1420.5,
			want: "1.42s",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, durationString(test.ms))
		})
	}
}

func record(level slog.Level, message string, attrs ...slog.Attr) slog.Record {
	r := slog.NewRecord(at, level, message, 0)
	r.AddAttrs(attrs...)
	return r
}

func access(method, path string, status int, duration float64) []slog.Attr {
	return []slog.Attr{
		slog.String("method", method),
		slog.String("path", path),
		slog.Int("status", status),
		slog.Float64("duration_ms", duration),
	}
}

func render(t *testing.T, handler slog.Handler, records ...slog.Record) string {
	t.Helper()

	var out bytes.Buffer
	if handler == nil {
		handler = Pretty(&out, &slog.HandlerOptions{Level: slog.LevelDebug})
	}

	for _, r := range records {
		require.NoError(t, handler.Handle(context.Background(), r))
	}

	return out.String()
}
