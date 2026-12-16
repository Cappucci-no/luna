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
)

// at is the fixed time every golden row starts with.
var at = time.Date(2026, time.December, 15, 17, 10, 1, 0, time.UTC)

// record builds a record at the fixed time with attrs.
func record(level slog.Level, message string, attrs ...slog.Attr) slog.Record {
	r := slog.NewRecord(at, level, message, 0)
	r.AddAttrs(attrs...)
	return r
}

// access is the attribute set the request pipeline records.
func access(method, path string, status int, duration float64) []slog.Attr {
	return []slog.Attr{
		slog.String("method", method),
		slog.String("path", path),
		slog.Int("status", status),
		slog.Float64("duration_ms", duration),
	}
}

// render runs handler over records and returns what it wrote.
func render(t *testing.T, handler slog.Handler, records ...slog.Record) string {
	t.Helper()

	var out bytes.Buffer
	if handler == nil {
		handler = Pretty(&out, &slog.HandlerOptions{Level: slog.LevelDebug})
	}

	for _, r := range records {
		if err := handler.Handle(context.Background(), r); err != nil {
			t.Fatalf("Handle: %v", err)
		}
	}

	return out.String()
}

func TestPrettyRendersAccessRowsInColumns(t *testing.T) {
	got := render(t, nil,
		record(slog.LevelInfo, "request completed", access("GET", "/health", 200, 0.128)...),
		record(slog.LevelWarn, "request completed", access("GET", "/users/42", 404, 0.092)...),
		record(slog.LevelError, "request completed", access("POST", "/orders", 500, 1420.5)...),
	)

	want := "" +
		"17:10:01.000 INFO  GET    /health         200  128µs\n" +
		"17:10:01.000 WARN  GET    /users/42       404   92µs\n" +
		"17:10:01.000 ERROR POST   /orders         500   1.42s\n"
	if got != want {
		t.Fatalf("rows:\n got %q\nwant %q", got, want)
	}
}

func TestPrettyWidensPathColumnForLongerPaths(t *testing.T) {
	got := render(t, nil,
		record(slog.LevelInfo, "request completed", access("GET", "/a", 200, 0.1)...),
		record(slog.LevelInfo, "request completed", access("GET", "/aaaaaaaaaaaaaaaaaaaaaaaa", 200, 0.1)...),
		record(slog.LevelInfo, "request completed", access("GET", "/a", 200, 0.1)...),
	)

	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3:\n%s", len(lines), got)
	}
	if lines[1] != "17:10:01.000 INFO  GET    /aaaaaaaaaaaaaaaaaaaaaaaa   200  100µs" {
		t.Fatalf("long row = %q", lines[1])
	}
	if !strings.Contains(lines[2], "/a"+strings.Repeat(" ", 26)+"200") {
		t.Fatalf("short row did not follow the widened column: %q", lines[2])
	}
}

func TestPrettyRendersMessageAndAttributes(t *testing.T) {
	out := &bytes.Buffer{}
	logger := slog.New(Handler(Pretty(out, &slog.HandlerOptions{Level: slog.LevelDebug})))

	logger.Info("server started", "engine", "native", "addr", "127.0.0.1:8080")

	line := out.String()
	if !strings.HasSuffix(line, " INFO  server started engine=native addr=127.0.0.1:8080\n") {
		t.Fatalf("line = %q", line)
	}
}

func TestPrettyKeepsFullRequestIDOnEveryRow(t *testing.T) {
	got := render(t, nil,
		record(slog.LevelInfo, "request completed",
			append(access("GET", "/x", 200, 0.1), slog.String("request_id", "01JH8K3X7M9Q"))...),
		record(slog.LevelWarn, "request completed",
			append(access("GET", "/x", 404, 0.1), slog.String("request_id", "01JH8K3X7M9Q"))...),
		record(slog.LevelError, "request completed",
			append(access("GET", "/x", 500, 0.1), slog.String("request_id", "01JH8K3X7M9Q"))...),
	)

	lines := strings.Split(strings.TrimSpace(got), "\n")
	for _, line := range lines {
		if !strings.HasSuffix(line, "request_id=01JH8K3X7M9Q") {
			t.Fatalf("row dropped part of the request id: %q", line)
		}
	}
}

func TestPrettyRendersStackAsIndentedBlock(t *testing.T) {
	stack := "goroutine 38 [running]:\nruntime/debug.Stack()\n\t/runtime/debug/stack.go:26\nrest.logRecovered(...)\n"
	got := render(t, nil,
		record(slog.LevelError, "handler panic",
			slog.String("method", "GET"),
			slog.String("path", "/v1/boom"),
			slog.Any("error", errors.New("nil pointer")),
			slog.String("stack", stack),
		),
	)

	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 5 {
		t.Fatalf("lines = %d:\n%s", len(lines), got)
	}
	if want := `17:10:01.000 ERROR handler panic method=GET path=/v1/boom error="nil pointer" stack:`; lines[0] != want {
		t.Fatalf("primary row:\n got %q\nwant %q", lines[0], want)
	}
	want := []string{
		strings.Repeat(" ", 20) + "│ goroutine 38 [running]:",
		strings.Repeat(" ", 20) + "│ runtime/debug.Stack()",
		strings.Repeat(" ", 20) + "│ \t/runtime/debug/stack.go:26",
		strings.Repeat(" ", 20) + "│ rest.logRecovered(...)",
	}
	for i, wantLine := range want {
		if lines[i+1] != wantLine {
			t.Fatalf("continuation %d:\n got %q\nwant %q", i, lines[i+1], wantLine)
		}
	}
}

func TestPrettyQuotesAmbiguousStrings(t *testing.T) {
	got := render(t, nil,
		record(slog.LevelError, "request failed",
			slog.String("error", "dial tcp: connection refused"),
			slog.String("path", "/v1/users"),
			slog.String("engine", "native"),
		),
	)

	line := strings.TrimSuffix(got, "\n")
	if !strings.Contains(line, `error="dial tcp: connection refused"`) {
		t.Fatalf("space-bearing value was not quoted: %q", line)
	}
	if !strings.Contains(line, "path=/v1/users") || !strings.Contains(line, "engine=native") {
		t.Fatalf("unambiguous values must stay bare: %q", line)
	}
}

func TestPrettyKeepsAttributesAboveGroups(t *testing.T) {
	out := &bytes.Buffer{}
	logger := slog.New(Handler(Pretty(out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	ctx := With(context.Background(), "tenant", "acme")

	logger.WithGroup("billing").InfoContext(ctx, "Charged.", "cents", 500)

	line := out.String()
	if !strings.Contains(line, "tenant=acme") || !strings.Contains(line, "billing.cents=500") {
		t.Fatalf("line = %q", line)
	}
}

func TestPrettyFiltersLevels(t *testing.T) {
	handler := Pretty(&bytes.Buffer{}, &slog.HandlerOptions{Level: slog.LevelWarn})

	if handler.Enabled(context.Background(), slog.LevelInfo) {
		t.Fatal("info recorded below the configured level")
	}
	if !handler.Enabled(context.Background(), slog.LevelWarn) {
		t.Fatal("warn dropped at the configured level")
	}
}

func TestPrettyColoursOnlyOnTerminals(t *testing.T) {
	if colorEnabled(&bytes.Buffer{}) {
		t.Fatal("buffer treated as a terminal")
	}

	t.Setenv("NO_COLOR", "1")
	if colorEnabled(os.Stderr) {
		t.Fatal("NO_COLOR ignored")
	}

	for level, want := range map[slog.Level]string{
		slog.LevelDebug: "\x1b[90m",
		slog.LevelInfo:  "\x1b[32m",
		slog.LevelWarn:  "\x1b[33m",
		slog.LevelError: "\x1b[31m",
	} {
		if got := color(level); got != want {
			t.Fatalf("color(%v) = %q, want %q", level, got, want)
		}
	}
}

func TestDurationString(t *testing.T) {
	cases := []struct {
		ms   float64
		want string
	}{
		{0.128, "128µs"},
		{0.092, "92µs"},
		{1.42, "1.42ms"},
		{999.5, "999.50ms"},
		{1420.5, "1.42s"},
	}
	for _, c := range cases {
		if got := durationString(c.ms); got != c.want {
			t.Fatalf("durationString(%v) = %q, want %q", c.ms, got, c.want)
		}
	}
}

// TestPrettySeparatesWideDurations proves a duration wider than its column keeps a
// gap, so a reader never sees "503201.60ms".
func TestPrettyWideDuration(t *testing.T) {
	got := render(t, nil, record(slog.LevelError, "request completed", access("GET", "/api/users/1", 503, 201.6)...))
	if want := "17:10:01.000 ERROR GET    /api/users/1    503 201.60ms\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
