package log

import (
	"context"
	"log/slog"
	"slices"
)

// A Source provides log attributes from a context.
type Source func(context.Context) []slog.Attr

// Handler returns a handler that includes context attributes.
// Additional sources are appended to an existing handler.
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

type handler struct {
	slog.Handler

	ungrouped slog.Handler
	grouped   []func(slog.Handler) slog.Handler
	sources   []Source
}

func (h handler) Handle(ctx context.Context, record slog.Record) error {
	attrs := h.collect(ctx)
	if len(attrs) == 0 {
		return h.Handler.Handle(ctx, record)
	}

	if len(h.grouped) == 0 {
		attrs = slices.DeleteFunc(attrs, func(attr slog.Attr) bool {
			return recordHasAttr(record, attr.Key)
		})
		if len(attrs) == 0 {
			return h.Handler.Handle(ctx, record)
		}

		record = record.Clone()
		record.AddAttrs(attrs...)

		return h.Handler.Handle(ctx, record)
	}

	// WithAttrs owns its slice. Keep the context immutable across log calls.
	inner := h.ungrouped.WithAttrs(attrs)
	for _, apply := range h.grouped {
		inner = apply(inner)
	}

	return inner.Handle(ctx, record)
}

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

func (h handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	return h.with(func(inner slog.Handler) slog.Handler { return inner.WithGroup(name) })
}

func (h handler) collect(ctx context.Context) []slog.Attr {
	var attrs []slog.Attr

	for _, source := range h.sources {
		if source != nil {
			attrs = appendUnique(attrs, source(ctx))
		}
	}

	return appendUnique(attrs, stored(ctx).logged)
}

func (h handler) with(apply func(slog.Handler) slog.Handler) handler {
	h.Handler = apply(h.Handler)
	h.grouped = append(slices.Clip(h.grouped), apply)

	return h
}

func appendUnique(dst, src []slog.Attr) []slog.Attr {
	for _, attr := range src {
		if !slices.ContainsFunc(dst, func(a slog.Attr) bool {
			return a.Key == attr.Key
		}) {
			dst = append(dst, attr)
		}
	}

	return dst
}

func recordHasAttr(record slog.Record, key string) bool {
	found := false
	record.Attrs(func(attr slog.Attr) bool {
		found = attr.Key == key
		return !found
	})

	return found
}
