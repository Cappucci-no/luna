package log_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/log"
)

func TestValuesReachEveryLineLoggedWithTheContext(t *testing.T) {
	var out bytes.Buffer
	logger := textLogger(&out)

	ctx := log.With(context.Background(), "tenant", "acme", slog.Int("plan", 2))
	ctx = log.With(ctx, "tenant", "globex")
	ctx = log.WithHidden(ctx, "token", "secret")

	logger.InfoContext(ctx, "Order placed.", "order", 42)
	logger.WithGroup("billing").InfoContext(log.Without(ctx, "plan"), "Charged.", "cents", 500)
	logger.Info("No context.")

	want := `level=INFO msg="Order placed." order=42 tenant=globex plan=2
level=INFO msg=Charged. tenant=globex billing.cents=500
level=INFO msg="No context."
`
	assert.Equal(t, want, out.String())
}

func TestValue(t *testing.T) {
	ctx := log.With(context.Background(), "tenant", "acme")
	ctx = log.WithHidden(ctx, "attempt", 2)
	tests := []struct {
		name string
		key  string
		want slog.Value
		ok   bool
	}{
		{
			name: "returns logged attribute",
			key:  "tenant",
			want: slog.StringValue("acme"),
			ok:   true,
		},
		{
			name: "ignores hidden attribute",
			key:  "attempt",
			want: slog.Value{},
			ok:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := log.Value(ctx, test.key)

			assert.Equal(t, test.ok, ok)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestHidden(t *testing.T) {
	ctx := log.WithHidden(context.Background(), "attempt", 2)
	removed := log.WithoutHidden(ctx, "attempt")
	tests := []struct {
		name   string
		ctx    context.Context
		lookup func(context.Context) (any, bool)
		want   any
		ok     bool
	}{
		{
			name: "converts through JSON",
			ctx:  ctx,
			lookup: func(ctx context.Context) (any, bool) {
				return log.Hidden[int64](ctx, "attempt")
			},
			want: int64(2),
			ok:   true,
		},
		{
			name: "rejects incompatible target type",
			ctx:  ctx,
			lookup: func(ctx context.Context) (any, bool) {
				return log.Hidden[string](ctx, "attempt")
			},
			want: "",
			ok:   false,
		},
		{
			name: "missing after removal",
			ctx:  removed,
			lookup: func(ctx context.Context) (any, bool) {
				return log.Hidden[int64](ctx, "attempt")
			},
			want: int64(0),
			ok:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := test.lookup(test.ctx)

			assert.Equal(t, test.ok, ok)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestAttrs(t *testing.T) {
	ctx := log.With(context.Background(), "tenant", "acme")
	ctx = log.WithHidden(ctx, "attempt", 2)

	attrs := log.Attrs(ctx)
	require.Len(t, attrs, 1)
	assert.Equal(t, "tenant", attrs[0].Key)
	assert.Equal(t, "acme", attrs[0].Value.String())
}

func TestLoggerGroups(t *testing.T) {
	ctx := log.With(context.Background(), "tenant", "acme")
	tests := []struct {
		name    string
		logger  func(*slog.Logger) *slog.Logger
		message string
		attrs   []any
		want    string
	}{
		{
			name: "logger attributes stay above groups",
			logger: func(logger *slog.Logger) *slog.Logger {
				return logger.With("service", "billing").WithGroup("billing")
			},
			message: "Charged.",
			attrs:   []any{"cents", 500},
			want:    "level=INFO msg=Charged. service=billing tenant=acme billing.cents=500\n",
		},
		{
			name: "empty group is ignored",
			logger: func(logger *slog.Logger) *slog.Logger {
				return logger.WithGroup("")
			},
			message: "Order placed.",
			want:    "level=INFO msg=\"Order placed.\" tenant=acme\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			logger := test.logger(textLogger(&out))
			logger.InfoContext(ctx, test.message, test.attrs...)

			assert.Equal(t, test.want, out.String())
		})
	}
}

func TestWithReplacesInPlace(t *testing.T) {
	ctx := log.With(context.Background(), "a", 1, "b", 2)
	ctx = log.With(ctx, "a", 3)

	var keys []string
	for _, attr := range log.Attrs(ctx) {
		keys = append(keys, attr.Key)
	}
	assert.Equal(t, []string{"a", "b"}, keys)
	value, ok := log.Value(ctx, "a")
	require.True(t, ok)
	assert.Equal(t, int64(3), value.Int64())
}

func textHandler(out *bytes.Buffer) slog.Handler {
	return log.Handler(slog.NewTextHandler(out, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return attr
		},
	}))
}

func textLogger(out *bytes.Buffer) *slog.Logger {
	return slog.New(textHandler(out))
}
