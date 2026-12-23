package log_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/log"
)

func attrSource(key string, value any) log.Source {
	return func(context.Context) []slog.Attr {
		return []slog.Attr{slog.Any(key, value)}
	}
}

func TestHandlerWithoutSourcesKeepsRecordUntouched(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(textHandler(&out))

	logger.InfoContext(context.Background(), "Order placed.", "order", 42)

	if want := "level=INFO msg=\"Order placed.\" order=42\n"; out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestHandlerAddsSourceAttributes(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(log.Handler(textHandler(&out), attrSource("request_id", "req-123")))

	logger.InfoContext(context.Background(), "Order placed.", "order", 42)

	if want := "level=INFO msg=\"Order placed.\" order=42 request_id=req-123\n"; out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestHandlerMergesSourcesInOrderAcrossWrapping(t *testing.T) {
	var out bytes.Buffer
	base := textHandler(&out)
	logger := slog.New(log.Handler(log.Handler(base, attrSource("tenant", "first"), attrSource("plan", 1)),
		attrSource("tenant", "second"), attrSource("role", "admin"), attrSource("plan", 2)))

	logger.Info("Order placed.", "order", 42)

	want := "level=INFO msg=\"Order placed.\" order=42 tenant=first plan=1 role=admin\n"
	if out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestHandlerSourcePrecedenceOverLogWith(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(log.Handler(textHandler(&out),
		attrSource("request_id", "req-123"), attrSource("tenant", "src")))
	ctx := log.With(context.Background(), "tenant", "ctx", "request_id", "forged", "user", 42)

	logger.InfoContext(ctx, "Order placed.")

	want := "level=INFO msg=\"Order placed.\" request_id=req-123 tenant=src user=42\n"
	if out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestHandlerRecordAttributesWinAtSameScope(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(log.Handler(textHandler(&out),
		attrSource("request_id", "req-123"), attrSource("tenant", "src")))

	logger.InfoContext(context.Background(), "Order placed.",
		"request_id", "local", "tenant", "local", "extra", 1)

	want := "level=INFO msg=\"Order placed.\" request_id=local tenant=local extra=1\n"
	if out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestHandlerKeepsSourceAboveGroup(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(log.Handler(textHandler(&out),
		attrSource("request_id", "req-123"), attrSource("tenant", "src"))).
		With("service", "billing").WithGroup("billing")
	ctx := log.With(context.Background(), "user", 42)

	logger.InfoContext(ctx, "Charged.", "request_id", "upstream-id", "cents", 500)

	want := "level=INFO msg=Charged. service=billing request_id=req-123 tenant=src user=42 billing.request_id=upstream-id billing.cents=500\n"
	if out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestHandlerSourceDoesNotMutateContextOrSourceAttrs(t *testing.T) {
	var out bytes.Buffer
	sourceAttrs := []slog.Attr{slog.String("tenant", "acme")}
	logger := slog.New(log.Handler(textHandler(&out), func(context.Context) []slog.Attr {
		return sourceAttrs
	}))
	ctx := log.With(context.Background(), "tenant", "globex", "plan", 2)

	logger.InfoContext(ctx, "one")
	logger.InfoContext(ctx, "two")

	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if !strings.HasSuffix(line, "tenant=acme plan=2") {
			t.Errorf("logged %q", line)
		}
	}
	if len(sourceAttrs) != 1 || sourceAttrs[0].Value.String() != "acme" {
		t.Errorf("source attributes mutated: %v", sourceAttrs)
	}
	attrs := log.Attrs(ctx)
	if len(attrs) != 2 || attrs[0].Value.String() != "globex" || attrs[1].Value.Int64() != 2 {
		t.Errorf("context attributes mutated: %v", attrs)
	}
}

func TestHandlerDeduplicatesRepeatedSource(t *testing.T) {
	var out bytes.Buffer
	source := attrSource("tenant", "acme")

	logger := slog.New(log.Handler(log.Handler(textHandler(&out), source), source))
	logger.Info("Order placed.")

	if got := strings.Count(out.String(), "tenant=acme"); got != 1 {
		t.Errorf("tenant appears %d times in %q, want 1", got, out.String())
	}
}

// Deduplication matches top-level record attributes by key. Attributes
// pre-bound with Logger.With live in the wrapped handler and anonymous groups
// hide their inner keys, so neither conflicts with a source attribute.
func TestHandlerScopeContract(t *testing.T) {
	t.Run("pre-bound logger attribute", func(t *testing.T) {
		var out bytes.Buffer
		logger := slog.New(log.Handler(textHandler(&out), attrSource("request_id", "from-source"))).
			With("request_id", "prebound")

		logger.Info("hello")

		logged := out.String()
		if got := strings.Count(logged, "request_id="); got != 2 ||
			!strings.Contains(logged, "request_id=prebound") ||
			!strings.Contains(logged, "request_id=from-source") {
			t.Errorf("logged %q, want both the pre-bound and source attributes", logged)
		}
	})

	t.Run("anonymous group", func(t *testing.T) {
		var out bytes.Buffer
		logger := slog.New(log.Handler(textHandler(&out), attrSource("request_id", "from-source")))

		logger.Info("hello", slog.Group("", slog.String("request_id", "anonymous")))

		logged := out.String()
		if got := strings.Count(logged, "request_id="); got != 2 ||
			!strings.Contains(logged, "request_id=anonymous") ||
			!strings.Contains(logged, "request_id=from-source") {
			t.Errorf("logged %q, want both the anonymous group and source attributes", logged)
		}
	})
}

func TestHandlerNilSourceIsIgnored(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(log.Handler(textHandler(&out), nil, attrSource("tenant", "acme")))

	logger.Info("Order placed.")

	if want := "level=INFO msg=\"Order placed.\" tenant=acme\n"; out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

type key struct{}

type lockedBuffer struct {
	mu  sync.Mutex
	out bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.out.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.out.String()
}

func TestHandlerConcurrentLogging(t *testing.T) {
	out := new(lockedBuffer)
	logger := slog.New(log.Handler(slog.NewTextHandler(out, nil), func(ctx context.Context) []slog.Attr {
		return []slog.Attr{slog.Int("request_id", ctx.Value(key{}).(int))}
	}))

	const (
		workers = 16
		lines   = 50
	)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := context.WithValue(context.Background(), key{}, i)
			for j := 0; j < lines; j++ {
				logger.WithGroup("g").With("worker", i).InfoContext(ctx, "hello", "line", j)
			}
		}()
	}
	wg.Wait()

	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(got) != workers*lines {
		t.Fatalf("got %d lines, want %d", len(got), workers*lines)
	}
	for _, line := range got {
		var worker, requestID string
		for _, field := range strings.Fields(line) {
			key, value, ok := strings.Cut(field, "=")
			if !ok {
				continue
			}
			switch key {
			case "g.worker":
				worker = value
			case "request_id":
				requestID = value
			}
		}
		if worker == "" || worker != requestID {
			t.Errorf("line %q mixes worker %q with request %q", line, worker, requestID)
		}
	}
}

func BenchmarkHandlerWithoutSource(b *testing.B) {
	logger := slog.New(log.Handler(slog.NewTextHandler(io.Discard, nil)))
	ctx := log.With(b.Context(), "tenant", "acme")

	b.ReportAllocs()
	for b.Loop() {
		logger.InfoContext(ctx, "completed")
	}
}

func BenchmarkHandlerWithSource(b *testing.B) {
	logger := slog.New(log.Handler(slog.NewTextHandler(io.Discard, nil),
		attrSource("request_id", "req-123")))
	ctx := log.With(b.Context(), "tenant", "acme")

	b.ReportAllocs()
	for b.Loop() {
		logger.InfoContext(ctx, "completed")
	}
}

func BenchmarkHandlerWithConflict(b *testing.B) {
	logger := slog.New(log.Handler(slog.NewTextHandler(io.Discard, nil),
		attrSource("request_id", "req-123"), attrSource("tenant", "src")))
	ctx := log.With(b.Context(), "tenant", "acme")

	b.ReportAllocs()
	for b.Loop() {
		logger.InfoContext(ctx, "completed", "request_id", "local")
	}
}

func BenchmarkHandlerWithGroup(b *testing.B) {
	logger := slog.New(log.Handler(slog.NewTextHandler(io.Discard, nil),
		attrSource("request_id", "req-123"))).WithGroup("billing")
	ctx := log.With(b.Context(), "tenant", "acme")

	b.ReportAllocs()
	for b.Loop() {
		logger.InfoContext(ctx, "completed", "cents", 500)
	}
}
