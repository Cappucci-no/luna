package log_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/log"
)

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

func TestHandler(t *testing.T) {
	tests := []struct {
		name    string
		handler func(slog.Handler) slog.Handler
		log     func(*slog.Logger)
		want    string
	}{
		{
			name: "without sources keeps record untouched",
			handler: func(inner slog.Handler) slog.Handler {
				return log.Handler(inner)
			},
			log: func(logger *slog.Logger) {
				logger.InfoContext(context.Background(), "Order placed.", "order", 42)
			},
			want: "level=INFO msg=\"Order placed.\" order=42\n",
		},
		{
			name: "adds source attributes",
			handler: func(inner slog.Handler) slog.Handler {
				return log.Handler(inner, attrSource("request_id", "req-123"))
			},
			log: func(logger *slog.Logger) {
				logger.InfoContext(context.Background(), "Order placed.", "order", 42)
			},
			want: "level=INFO msg=\"Order placed.\" order=42 request_id=req-123\n",
		},
		{
			name: "merges sources in order across wrapping",
			handler: func(inner slog.Handler) slog.Handler {
				return log.Handler(
					log.Handler(inner, attrSource("tenant", "first"), attrSource("plan", 1)),
					attrSource("tenant", "second"), attrSource("role", "admin"), attrSource("plan", 2),
				)
			},
			log: func(logger *slog.Logger) {
				logger.Info("Order placed.", "order", 42)
			},
			want: "level=INFO msg=\"Order placed.\" order=42 tenant=first plan=1 role=admin\n",
		},
		{
			name: "source precedence over log.With",
			handler: func(inner slog.Handler) slog.Handler {
				return log.Handler(inner, attrSource("request_id", "req-123"), attrSource("tenant", "src"))
			},
			log: func(logger *slog.Logger) {
				ctx := log.With(context.Background(), "tenant", "ctx", "request_id", "forged", "user", 42)
				logger.InfoContext(ctx, "Order placed.")
			},
			want: "level=INFO msg=\"Order placed.\" request_id=req-123 tenant=src user=42\n",
		},
		{
			name: "record attributes win at same scope",
			handler: func(inner slog.Handler) slog.Handler {
				return log.Handler(inner, attrSource("request_id", "req-123"), attrSource("tenant", "src"))
			},
			log: func(logger *slog.Logger) {
				logger.InfoContext(context.Background(), "Order placed.",
					"request_id", "local", "tenant", "local", "extra", 1)
			},
			want: "level=INFO msg=\"Order placed.\" request_id=local tenant=local extra=1\n",
		},
		{
			name: "keeps source above group",
			handler: func(inner slog.Handler) slog.Handler {
				return log.Handler(inner, attrSource("request_id", "req-123"), attrSource("tenant", "src"))
			},
			log: func(logger *slog.Logger) {
				ctx := log.With(context.Background(), "user", 42)
				logger.With("service", "billing").WithGroup("billing").
					InfoContext(ctx, "Charged.", "request_id", "upstream-id", "cents", 500)
			},
			want: "level=INFO msg=Charged. service=billing request_id=req-123 tenant=src user=42 billing.request_id=upstream-id billing.cents=500\n",
		},
		{
			name: "deduplicates repeated source",
			handler: func(inner slog.Handler) slog.Handler {
				source := attrSource("tenant", "acme")
				return log.Handler(log.Handler(inner, source), source)
			},
			log: func(logger *slog.Logger) {
				logger.Info("Order placed.")
			},
			want: "level=INFO msg=\"Order placed.\" tenant=acme\n",
		},
		{
			name: "ignores nil source",
			handler: func(inner slog.Handler) slog.Handler {
				return log.Handler(inner, nil, attrSource("tenant", "acme"))
			},
			log: func(logger *slog.Logger) {
				logger.Info("Order placed.")
			},
			want: "level=INFO msg=\"Order placed.\" tenant=acme\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := slog.New(test.handler(textHandler(&out)))
			test.log(logger)

			assert.Equal(t, test.want, out.String())
		})
	}
}

func TestHandlerDoesNotMutateContextOrSourceAttrs(t *testing.T) {
	var out bytes.Buffer
	sourceAttrs := []slog.Attr{slog.String("tenant", "acme")}
	logger := slog.New(log.Handler(textHandler(&out), func(context.Context) []slog.Attr {
		return sourceAttrs
	}))
	ctx := log.With(context.Background(), "tenant", "globex", "plan", 2)

	logger.InfoContext(ctx, "one")
	logger.InfoContext(ctx, "two")

	assert.Equal(t, "level=INFO msg=one tenant=acme plan=2\nlevel=INFO msg=two tenant=acme plan=2\n", out.String())
	require.Len(t, sourceAttrs, 1)
	assert.Equal(t, "acme", sourceAttrs[0].Value.String())
	attrs := log.Attrs(ctx)
	require.Len(t, attrs, 2)
	assert.Equal(t, "globex", attrs[0].Value.String())
	assert.Equal(t, int64(2), attrs[1].Value.Int64())
}

// Deduplication matches top-level record attributes by key. Pre-bound and
// anonymous-group attributes remain in separate scopes.
func TestHandlerScopeContract(t *testing.T) {
	tests := []struct {
		name string
		log  func(*slog.Logger)
		want string
	}{
		{
			name: "pre-bound logger attribute",
			log: func(logger *slog.Logger) {
				logger.With("request_id", "prebound").Info("hello")
			},
			want: "prebound",
		},
		{
			name: "anonymous group",
			log: func(logger *slog.Logger) {
				logger.Info("hello", slog.Group("", slog.String("request_id", "anonymous")))
			},
			want: "anonymous",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := slog.New(log.Handler(textHandler(&out), attrSource("request_id", "from-source")))
			test.log(logger)

			logged := out.String()
			assert.Equal(t, 2, strings.Count(logged, "request_id="))
			assert.Contains(t, logged, "request_id="+test.want)
			assert.Contains(t, logged, "request_id=from-source")
		})
	}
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
	require.Len(t, got, workers*lines)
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
		assert.NotEmpty(t, worker, "line %q", line)
		assert.Equal(t, worker, requestID, "line %q", line)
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

func attrSource(k string, value any) log.Source {
	return func(context.Context) []slog.Attr {
		return []slog.Attr{slog.Any(k, value)}
	}
}
