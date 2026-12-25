package log

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
)

type (
	contextKey struct{}

	set struct {
		logged []slog.Attr

		hidden []hiddenValue
	}

	hiddenValue struct {
		key   string
		value any
	}
)

// With returns a context with the given log attributes attached.
// Repeated keys replace earlier values in place.
//
//	ctx := log.With(ctx, "tenant", "acme")
func With(ctx context.Context, args ...any) context.Context {
	attrs := slog.Group("", args...).Value.Group()
	s := stored(ctx)
	s.logged = merge(s.logged, attrs)

	return context.WithValue(ctx, contextKey{}, s)
}

// Without returns a context without the logged attributes for the given keys.
//
//	ctx = log.Without(ctx, "plan")
func Without(ctx context.Context, keys ...string) context.Context {
	s := stored(ctx)
	s.logged = slices.DeleteFunc(slices.Clone(s.logged), func(attr slog.Attr) bool {
		return slices.Contains(keys, attr.Key)
	})

	return context.WithValue(ctx, contextKey{}, s)
}

// Value returns the logged attribute for key and reports whether it exists.
//
//	tenant, ok := log.Value(ctx, "tenant")
func Value(ctx context.Context, key string) (slog.Value, bool) {
	attrs := stored(ctx).logged
	at := slices.IndexFunc(attrs, func(attr slog.Attr) bool { return attr.Key == key })
	if at < 0 {
		return slog.Value{}, false
	}

	return attrs[at].Value, true
}

// Attrs returns a copy of the logged attributes in insertion order.
//
//	attrs := log.Attrs(ctx)
func Attrs(ctx context.Context) []slog.Attr {
	return slices.Clone(stored(ctx).logged)
}

// WithHidden returns a context with a hidden value stored under key.
// Hidden values are excluded from log output, and repeated keys replace earlier values.
//
//	ctx = log.WithHidden(ctx, "token", token)
func WithHidden(ctx context.Context, key string, value any) context.Context {
	s := stored(ctx)
	hidden := slices.DeleteFunc(slices.Clone(s.hidden), func(entry hiddenValue) bool {
		return entry.key == key
	})
	s.hidden = append(hidden, hiddenValue{key: key, value: value})

	return context.WithValue(ctx, contextKey{}, s)
}

// Hidden returns the hidden value for key as T and reports whether the lookup succeeded.
// Values of another type are converted through JSON.
//
//	attempt, ok := log.Hidden[int64](ctx, "attempt")
func Hidden[T any](ctx context.Context, key string) (T, bool) {
	var zero T

	hidden := stored(ctx).hidden
	at := slices.IndexFunc(hidden, func(entry hiddenValue) bool {
		return entry.key == key
	})
	if at < 0 {
		return zero, false
	}

	if value, ok := hidden[at].value.(T); ok {
		return value, true
	}

	raw, err := json.Marshal(hidden[at].value)
	if err != nil {
		return zero, false
	}

	var decoded T
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return zero, false
	}

	return decoded, true
}

// WithoutHidden returns a context without the hidden values for the given keys.
//
//	ctx = log.WithoutHidden(ctx, "token")
func WithoutHidden(ctx context.Context, keys ...string) context.Context {
	s := stored(ctx)
	s.hidden = slices.DeleteFunc(slices.Clone(s.hidden), func(entry hiddenValue) bool {
		return slices.Contains(keys, entry.key)
	})

	return context.WithValue(ctx, contextKey{}, s)
}

func stored(ctx context.Context) set {
	s, _ := ctx.Value(contextKey{}).(set)

	return s
}

func merge(attrs, added []slog.Attr) []slog.Attr {
	merged := slices.Clone(attrs)
	for _, attr := range added {
		if at := slices.IndexFunc(merged, func(existing slog.Attr) bool {
			return existing.Key == attr.Key
		}); at >= 0 {
			merged[at] = attr
		} else {
			merged = append(merged, attr)
		}
	}

	return merged
}
