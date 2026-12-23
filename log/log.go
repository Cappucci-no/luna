package log

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
)

type contextKey struct{}

type set struct {
	logged []slog.Attr

	hidden []hiddenValue
}

type hiddenValue struct {
	key   string
	value any
}

func stored(ctx context.Context) set {
	s, _ := ctx.Value(contextKey{}).(set)

	return s
}

func With(ctx context.Context, args ...any) context.Context {
	attrs := slog.Group("", args...).Value.Group()
	s := stored(ctx)
	s.logged = merge(s.logged, attrs)

	return context.WithValue(ctx, contextKey{}, s)
}

func merge(attrs, added []slog.Attr) []slog.Attr {
	merged := slices.Clone(attrs)
	for _, attr := range added {
		if at := slices.IndexFunc(merged, func(a slog.Attr) bool { return a.Key == attr.Key }); at >= 0 {
			merged[at] = attr
		} else {
			merged = append(merged, attr)
		}
	}

	return merged
}

func Without(ctx context.Context, keys ...string) context.Context {
	s := stored(ctx)
	s.logged = slices.DeleteFunc(slices.Clone(s.logged), func(a slog.Attr) bool {
		return slices.Contains(keys, a.Key)
	})

	return context.WithValue(ctx, contextKey{}, s)
}

func Value(ctx context.Context, key string) (slog.Value, bool) {
	logged := stored(ctx).logged
	at := slices.IndexFunc(logged, func(a slog.Attr) bool { return a.Key == key })
	if at < 0 {
		return slog.Value{}, false
	}

	return logged[at].Value, true
}

func Attrs(ctx context.Context) []slog.Attr {
	return slices.Clone(stored(ctx).logged)
}

func WithHidden(ctx context.Context, key string, value any) context.Context {
	s := stored(ctx)
	hidden := slices.DeleteFunc(slices.Clone(s.hidden), func(h hiddenValue) bool { return h.key == key })
	s.hidden = append(hidden, hiddenValue{key: key, value: value})

	return context.WithValue(ctx, contextKey{}, s)
}

func Hidden[T any](ctx context.Context, key string) (T, bool) {
	var zero T

	hidden := stored(ctx).hidden
	at := slices.IndexFunc(hidden, func(h hiddenValue) bool { return h.key == key })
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

func WithoutHidden(ctx context.Context, keys ...string) context.Context {
	s := stored(ctx)
	s.hidden = slices.DeleteFunc(slices.Clone(s.hidden), func(h hiddenValue) bool {
		return slices.Contains(keys, h.key)
	})

	return context.WithValue(ctx, contextKey{}, s)
}
