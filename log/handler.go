package log

import (
	"context"
	"log/slog"
	"slices"
)

// A Source provides log attributes from a context.
type Source func(context.Context) []slog.Attr

type handler struct {
	slog.Handler

	ungrouped slog.Handler
	grouped   []func(slog.Handler) slog.Handler
	sources   []Source
}

// Handler returns a handler that adds attributes from the given sources.
// Wrapping the returned handler appends sources; earlier sources take precedence
// over later sources and context attributes.
//
//	logger := slog.New(log.Handler(inner))
func Handler(inner slog.Handler, sources ...Source) slog.Handler {
	if h, ok := inner.(handler); ok {
		h.sources = append(slices.Clip(h.sources), sources...)
		return h
	}

	return handler{
		Handler:   inner,
		ungrouped: inner,
		sources:   slices.Clone(sources),
	}
}

// Handle logs r with the collected context attributes.
func (h handler) Handle(ctx context.Context, r slog.Record) error {
	attrs := h.collect(ctx)
	if len(attrs) == 0 {
		return h.Handler.Handle(ctx, r)
	}

	if len(h.grouped) == 0 {
		attrs = slices.DeleteFunc(attrs, func(attr slog.Attr) bool {
			return recordHasAttr(r, attr.Key)
		})
		if len(attrs) == 0 {
			return h.Handler.Handle(ctx, r)
		}

		r = r.Clone()
		r.AddAttrs(attrs...)

		return h.Handler.Handle(ctx, r)
	}

	// WithAttrs owns its slice. Keep the context immutable across log calls.
	inner := h.ungrouped.WithAttrs(attrs)
	for _, apply := range h.grouped {
		inner = apply(inner)
	}

	return inner.Handle(ctx, r)
}

// WithAttrs returns a handler with attrs bound to subsequent records.
func (h handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(h.grouped) == 0 {
		h.Handler = h.Handler.WithAttrs(attrs)
		h.ungrouped = h.Handler

		return h
	}

	return h.with(func(inner slog.Handler) slog.Handler {
		return inner.WithAttrs(slices.Clone(attrs))
	})
}

// WithGroup returns a handler with name added to its group path.
func (h handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	return h.with(func(inner slog.Handler) slog.Handler { return inner.WithGroup(name) })
}

// collect gathers source attributes followed by context attributes,
// keeping the first value for each key.
func (h handler) collect(ctx context.Context) []slog.Attr {
	var attrs []slog.Attr

	for _, source := range h.sources {
		if source != nil {
			attrs = appendUnique(attrs, source(ctx))
		}
	}

	return appendUnique(attrs, stored(ctx).logged)
}

// with applies fn to the wrapped handler and appends it to the replay chain.
func (h handler) with(apply func(slog.Handler) slog.Handler) handler {
	h.Handler = apply(h.Handler)
	h.grouped = append(slices.Clip(h.grouped), apply)

	return h
}

func appendUnique(dst, src []slog.Attr) []slog.Attr {
	for _, attr := range src {
		if !slices.ContainsFunc(dst, func(existing slog.Attr) bool {
			return existing.Key == attr.Key
		}) {
			dst = append(dst, attr)
		}
	}

	return dst
}

func recordHasAttr(r slog.Record, key string) bool {
	found := false
	r.Attrs(func(attr slog.Attr) bool {
		found = attr.Key == key
		return !found
	})

	return found
}
