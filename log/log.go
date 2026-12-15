// Package log attaches contextual key-value pairs to a [context.Context] so every
// log entry written with that context includes them, and keeps values that must
// travel with the context without reaching log output.
//
// The application logger is built by luna and its handler is wrapped with
// [Handler], so records written through slog.InfoContext and friends pick these
// attributes up automatically. Because the framework logs through the request
// context too, attributes attached there also appear on the records rest writes
// for failed handlers and recovered panics:
//
//	func Tenant(c *rest.Context, next rest.Handler) error {
//		tenant, _, _ := strings.Cut(c.Req.Host(), ".")
//		c.Req.SetContext(log.With(c.Req.Context(), "tenant", tenant))
//
//		return next(c)
//	}
//
// Use [WithHidden] and [Hidden] for values that code needs and logs must not
// show, such as an impersonator's identifier. Remove values with [Without] and
// [WithoutHidden], and inspect logged attributes with [Value] and [Attrs].
//
// Because context values are immutable, adding or removing attributes returns a
// derived context, just like [context.WithValue].
package log

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
)

// contextKey identifies the values this package stores in a context.
type contextKey struct{}

// set is what one context carries. A context's set never changes: each change
// derives a new one.
type set struct {
	// logged are the attributes every record written with the context carries.
	logged []slog.Attr
	// hidden are the values stored for code, which never reach log output.
	hidden []hiddenValue
}

// hiddenValue is one value stored with [WithHidden].
type hiddenValue struct {
	key   string
	value any
}

// stored returns the set a context carries, or the zero set.
func stored(ctx context.Context) set {
	s, _ := ctx.Value(contextKey{}).(set)

	return s
}

// With returns a copy of ctx carrying the given logging attributes so every log
// line written with that context includes them. Pass alternating key-value pairs
// or [slog.Attr] values, matching [slog.Logger.With]:
//
//	ctx = log.With(ctx, "tenant", tenant.Slug, "plan", tenant.Plan)
//
// A key the context already carries is replaced in the position it first
// appeared in. Values that are not [slog.Attr] values are wrapped the way slog
// wraps a key-value pair; an odd argument list yields a malformed attribute
// rather than failing silently.
func With(ctx context.Context, args ...any) context.Context {
	return withLogged(ctx, slog.Group("", args...).Value.Group()...)
}

// withLogged adds attributes to the values the context's log lines carry.
func withLogged(ctx context.Context, attrs ...slog.Attr) context.Context {
	s := stored(ctx)
	s.logged = merge(s.logged, attrs)

	return context.WithValue(ctx, contextKey{}, s)
}

// merge returns a copy of attrs with added in place of the same keys, appending
// keys that are new.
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

// Without returns a copy of ctx whose logging attributes no longer include the
// named keys, so subsequent log lines omit them.
func Without(ctx context.Context, keys ...string) context.Context {
	s := stored(ctx)
	s.logged = slices.DeleteFunc(slices.Clone(s.logged), func(a slog.Attr) bool {
		return slices.Contains(keys, a.Key)
	})

	return context.WithValue(ctx, contextKey{}, s)
}

// Value returns the logged attribute stored in ctx for key, and whether the
// context carries one:
//
//	if tenant, ok := log.Value(ctx, "tenant"); ok {
//		slug := tenant.String()
//	}
//
// Hidden values are not reported; read them with [Hidden].
func Value(ctx context.Context, key string) (slog.Value, bool) {
	logged := stored(ctx).logged
	at := slices.IndexFunc(logged, func(a slog.Attr) bool { return a.Key == key })
	if at < 0 {
		return slog.Value{}, false
	}

	return logged[at].Value, true
}

// Attrs returns a copy of every logged attribute carried by ctx, in the order
// the keys were first added. Hidden values are excluded, so the result is safe
// to hand to a custom logger or an error tracker.
func Attrs(ctx context.Context) []slog.Attr {
	return slices.Clone(stored(ctx).logged)
}

// WithHidden returns a copy of ctx carrying value under key. Hidden values are
// omitted from log output but stay readable with [Hidden], so code can pass an
// identifier along a request or an operation without recording it.
func WithHidden(ctx context.Context, key string, value any) context.Context {
	s := stored(ctx)
	hidden := slices.DeleteFunc(slices.Clone(s.hidden), func(h hiddenValue) bool { return h.key == key })
	s.hidden = append(hidden, hiddenValue{key: key, value: value})

	return context.WithValue(ctx, contextKey{}, s)
}

// Hidden retrieves the hidden value stored in ctx under key as type T, and
// whether a convertible value is present:
//
//	impersonator, ok := log.Hidden[int64](ctx, "impersonator")
//
// A value that is already a T is returned as is. Otherwise it converts through
// JSON, so an int stored by one layer reads back as the int64 another layer
// expects:
//
//	ctx = log.WithHidden(ctx, "attempt", 2)
//	n, ok := log.Hidden[int64](ctx, "attempt") // 2, true
//
// A zero T with false is returned when the key is absent, when the value cannot
// be encoded, or when it does not decode into T.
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

// WithoutHidden returns a copy of ctx without the hidden values of the keys.
func WithoutHidden(ctx context.Context, keys ...string) context.Context {
	s := stored(ctx)
	s.hidden = slices.DeleteFunc(slices.Clone(s.hidden), func(h hiddenValue) bool {
		return slices.Contains(keys, h.key)
	})

	return context.WithValue(ctx, contextKey{}, s)
}

// Handler wraps inner so every record written with a context includes the
// attributes that context carries. Context attributes always land at the top
// level of the record, even when the logger has groups from WithGroup:
//
//	var out bytes.Buffer
//	logger := slog.New(log.Handler(slog.NewTextHandler(&out, nil)))
//	ctx := log.With(context.Background(), "tenant", "acme")
//
//	logger.InfoContext(ctx, "Order placed.", "order", 42)
//	logger.WithGroup("billing").InfoContext(ctx, "Charged.", "cents", 500)
//
//	logs "tenant=acme order=42" and "tenant=acme billing.cents=500".
//
// Wrapping a handler that already injects context attributes returns it
// unchanged, so the application logger can be wrapped without knowing whether
// it was built by luna or supplied by the application.
func Handler(inner slog.Handler) slog.Handler {
	if _, wrapped := inner.(handler); wrapped {
		return inner
	}

	return handler{Handler: inner, ungrouped: inner}
}

// handler remembers the handler it had before its first group, and replays the
// WithAttrs and WithGroup calls made since, so the attributes it takes from the
// context stay at the top level of the record.
type handler struct {
	slog.Handler

	// ungrouped is the handler before any group was applied.
	ungrouped slog.Handler
	// grouped are the WithAttrs and WithGroup calls made after the first group,
	// in order.
	grouped []func(slog.Handler) slog.Handler
}

// Handle adds the context attributes to the record, below any group the logger
// has opened.
func (h handler) Handle(ctx context.Context, record slog.Record) error {
	attrs := stored(ctx).logged
	switch {
	case len(attrs) == 0:
		return h.Handler.Handle(ctx, record)
	case len(h.grouped) == 0:
		record = record.Clone()
		record.AddAttrs(attrs...)

		return h.Handler.Handle(ctx, record)
	}

	inner := h.ungrouped.WithAttrs(attrs)
	for _, apply := range h.grouped {
		inner = apply(inner)
	}

	return inner.Handle(ctx, record)
}

// Enabled reports whether inner handles the level.
func (h handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.Handler.Enabled(ctx, level)
}

// WithAttrs returns a handler whose records also carry attrs.
func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(h.grouped) == 0 {
		h.Handler = h.Handler.WithAttrs(attrs)
		h.ungrouped = h.Handler

		return h
	}

	return h.with(func(inner slog.Handler) slog.Handler { return inner.WithAttrs(attrs) })
}

// WithGroup returns a handler whose records nest under name.
func (h handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	return h.with(func(inner slog.Handler) slog.Handler { return inner.WithGroup(name) })
}

// with applies a change to the current handler and remembers it for replaying
// after the context attributes.
func (h handler) with(apply func(slog.Handler) slog.Handler) handler {
	h.Handler = apply(h.Handler)
	h.grouped = append(slices.Clip(h.grouped), apply)

	return h
}
