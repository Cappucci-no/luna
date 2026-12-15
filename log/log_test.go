package log_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/log"
)

// textLogger returns a logger that writes through log.Handler with the time
// attribute dropped, so expectations stay stable.
func textLogger(out *bytes.Buffer) *slog.Logger {
	return slog.New(log.Handler(slog.NewTextHandler(out, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return attr
		},
	})))
}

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
	if out.String() != want {
		t.Errorf("logged\n%s\nwant\n%s", out.String(), want)
	}
}

func TestValuesReadBack(t *testing.T) {
	ctx := log.With(context.Background(), "tenant", "acme")
	// An int reads back as the int64 another layer asks for.
	ctx = log.WithHidden(ctx, "attempt", 2)

	if tenant, ok := log.Value(ctx, "tenant"); !ok || tenant.String() != "acme" {
		t.Errorf("Value returned %v, %t", tenant, ok)
	}
	if _, ok := log.Value(ctx, "attempt"); ok {
		t.Error("Value returned a hidden value")
	}
	if attempt, ok := log.Hidden[int64](ctx, "attempt"); !ok || attempt != 2 {
		t.Errorf("Hidden returned %d, %t", attempt, ok)
	}
	if _, ok := log.Hidden[string](ctx, "attempt"); ok {
		t.Error("Hidden returned a value of another type")
	}
	if _, ok := log.Hidden[int64](log.WithoutHidden(ctx, "attempt"), "attempt"); ok {
		t.Error("WithoutHidden kept the value")
	}
	if attrs := log.Attrs(ctx); len(attrs) != 1 || !strings.HasPrefix(attrs[0].String(), "tenant=acme") {
		t.Errorf("Attrs returned %v", attrs)
	}
}

func TestHandlerWrapsOnce(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(log.Handler(log.Handler(slog.NewTextHandler(&out, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return attr
		},
	}))))

	logger.InfoContext(log.With(context.Background(), "tenant", "acme"), "Order placed.")

	if got := strings.Count(out.String(), "tenant=acme"); got != 1 {
		t.Errorf("tenant appears %d times in %q, want 1", got, out.String())
	}
}

// TestLoggerAttributesStayAboveGroups checks the replay used to keep context
// attributes out of a group, and the attributes the logger itself was built with.
func TestLoggerAttributesStayAboveGroups(t *testing.T) {
	var out bytes.Buffer
	logger := textLogger(&out).With("service", "billing").WithGroup("billing")

	logger.InfoContext(log.With(context.Background(), "tenant", "acme"), "Charged.", "cents", 500)

	want := "level=INFO msg=Charged. service=billing tenant=acme billing.cents=500\n"
	if out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestWithGroupAndEmptyGroup(t *testing.T) {
	var out bytes.Buffer
	logger := textLogger(&out).WithGroup("")

	logger.InfoContext(log.With(context.Background(), "tenant", "acme"), "Order placed.")

	if want := "level=INFO msg=\"Order placed.\" tenant=acme\n"; out.String() != want {
		t.Errorf("logged %q, want %q", out.String(), want)
	}
}

func TestWithReplacesInPlace(t *testing.T) {
	ctx := log.With(context.Background(), "a", 1, "b", 2)
	ctx = log.With(ctx, "a", 3)

	var keys []string
	for _, attr := range log.Attrs(ctx) {
		keys = append(keys, attr.Key)
	}
	if got := strings.Join(keys, ","); got != "a,b" {
		t.Errorf("keys are %s, want a,b", got)
	}
	if value, ok := log.Value(ctx, "a"); !ok || value.Int64() != 3 {
		t.Errorf("Value returned %v, %t", value, ok)
	}
}
