package log

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Pretty returns a handler that renders one aligned line per record for a person
// reading a terminal. It is a presentation format, not a machine format: keep the
// text or json handler in production.
//
// Every row starts with the time and the level, which are colourised when the
// output is a terminal and NO_COLOR is unset. A record that carries a request's
// method, path and status renders as an access row — method, path, status and
// duration in columns, no message, because the request is the subject. Every other
// record renders its message followed by its attributes.
//
// Attributes that are not columns follow as key=value pairs, still grouped when
// the logger has groups. A value spanning several lines, such as a panic stack,
// follows its own key on continuation lines indented under the message column and
// prefixed with a bar, so it reads as one block owned by the record. Values are
// never altered: a request id keeps its full length on every row, and only strings
// that would be ambiguous to read or to parse are quoted.
//
// Pretty renders its own layout, so ReplaceAttr and AddSource in options do not
// apply; only the level is used.
func Pretty(out io.Writer, options *slog.HandlerOptions) slog.Handler {
	level := slog.LevelInfo
	if options != nil && options.Level != nil {
		level = options.Level.Level()
	}

	state := &prettyState{out: out, color: colorEnabled(out)}
	state.width.Store(pathWidth)

	return &prettyHandler{state: state, level: level}
}

// pathWidth is the column width a path starts at, so short paths line up before
// the column has to grow.
const pathWidth = 16

// prettyState is shared by every handler derived through WithAttrs and WithGroup:
// they write to the same destination and share one path column width.
type prettyState struct {
	mu    sync.Mutex
	out   io.Writer
	color bool
	width atomic.Int32
}

// observe reports the column width to pad value to, widening it in steps of four
// so the column follows the paths an application actually serves.
func (s *prettyState) observe(length int) int {
	width := int(s.width.Load())
	if length <= width {
		return width
	}

	for {
		widened := (length + 3) &^ 3
		if s.width.CompareAndSwap(int32(width), int32(widened)) {
			return widened
		}
		width = int(s.width.Load())
		if length <= width {
			return width
		}
	}
}

type prettyHandler struct {
	state  *prettyState
	level  slog.Level
	attrs  []slog.Attr
	groups []string
}

// Enabled reports whether the handler records level.
func (h *prettyHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

// WithAttrs returns a handler that renders attrs on every record. Keys are
// qualified with the groups in force now, so a group added later does not move
// them: attributes a logger already carries stay above groups, the same way the
// text handler renders them.
func (h *prettyHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}

	derived := *h
	derived.attrs = make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	derived.attrs = append(derived.attrs, h.attrs...)
	for _, attr := range attrs {
		derived.attrs = append(derived.attrs, slog.Attr{Key: h.key(attr.Key), Value: attr.Value})
	}

	return &derived
}

// WithGroup returns a handler that prefixes rendered keys with name.
func (h *prettyHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}

	derived := *h
	derived.groups = append(append([]string{}, h.groups...), name)
	return &derived
}

// Handle writes one line for r.
func (h *prettyHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := make([]slog.Attr, 0, len(h.attrs)+r.NumAttrs())
	attrs = append(attrs, h.attrs...)
	r.Attrs(func(attr slog.Attr) bool {
		attrs = append(attrs, slog.Attr{Key: h.key(attr.Key), Value: attr.Value})
		return true
	})

	var (
		method   string
		path     string
		status   int64
		duration float64
		hasPath  bool
		hasCode  bool
	)
	for _, attr := range attrs {
		switch attr.Key {
		case "method":
			method = attr.Value.String()
		case "path":
			path = attr.Value.String()
			hasPath = true
		case "status":
			status = attr.Value.Int64()
			hasCode = true
		case "duration_ms":
			duration = attr.Value.Float64()
		}
	}

	access := hasPath && hasCode

	var row bytes.Buffer
	row.WriteString(r.Time.Format("15:04:05.000"))
	row.WriteByte(' ')
	h.writeLevel(&row, r.Level)

	if access {
		row.WriteString(pad(method, 7, false))
		row.WriteString(pad(path, h.state.observe(len(path)), false))
		row.WriteString(pad(strconv.FormatInt(status, 10), 3, true))
		// A duration wider than its column would otherwise touch the status.
		if text := durationString(duration); len(text) >= 8 {
			row.WriteByte(' ')
			row.WriteString(text)
		} else {
			row.WriteString(pad(text, 8, true))
		}
	} else {
		row.WriteString(r.Message)
	}

	// Inline attributes first, then the ones that open a continuation block, so the
	// primary row never ends with a key whose value continues below it.
	var lines []string
	for _, attr := range attrs {
		if attr.Equal(slog.Attr{}) || (access && isColumn(attr.Key)) || isMultiline(attr.Value) {
			continue
		}
		h.writeAttr(&row, &lines, attr.Key, attr.Value)
	}
	for _, attr := range attrs {
		if attr.Equal(slog.Attr{}) || (access && isColumn(attr.Key)) || !isMultiline(attr.Value) {
			continue
		}
		h.writeAttr(&row, &lines, attr.Key, attr.Value)
	}

	writeRow(&row, lines)

	h.state.mu.Lock()
	defer h.state.mu.Unlock()

	_, err := io.WriteString(h.state.out, row.String())
	return err
}

// isMultiline reports whether value opens a continuation block.
func isMultiline(value slog.Value) bool {
	return value.Kind() != slog.KindGroup && strings.Contains(value.String(), "\n")
}

// isColumn reports whether key is rendered by the access columns.
func isColumn(key string) bool {
	switch key {
	case "method", "path", "status", "duration_ms":
		return true
	}
	return false
}

// key qualifies name with the handler's groups.
func (h *prettyHandler) key(name string) string {
	if name == "" || len(h.groups) == 0 {
		return name
	}

	return strings.Join(h.groups, ".") + "." + name
}

// writeLevel writes the padded level, colourised when the destination is a
// terminal.
func (h *prettyHandler) writeLevel(out *bytes.Buffer, level slog.Level) {
	name := pad(level.String(), 6, false)
	if h.state.color {
		out.WriteString(color(level))
		out.WriteString(name)
		out.WriteString("\x1b[0m")
		return
	}

	out.WriteString(name)
}

// writeAttr writes " key=value". A value that spans lines is written as "key:"
// followed by indented continuation lines, so a stack trace stays one block owned
// by its record instead of tearing the table apart. The key is already qualified
// by WithAttrs or Handle.
func (h *prettyHandler) writeAttr(out *bytes.Buffer, lines *[]string, key string, value slog.Value) {
	if value.Kind() == slog.KindGroup {
		for _, member := range value.Group() {
			h.writeAttr(out, lines, key+"."+member.Key, member.Value)
		}
		return
	}

	text := value.String()
	if strings.Contains(text, "\n") {
		out.WriteByte(' ')
		out.WriteString(key)
		out.WriteByte(':')
		*lines = append(*lines, splitLines(text)...)

		return
	}

	out.WriteByte(' ')
	out.WriteString(key)
	out.WriteByte('=')
	out.WriteString(quoteValue(value, text))
}

// splitLines splits a multi-line value, dropping the empty tail a trailing newline
// would otherwise produce.
func splitLines(text string) []string {
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}

	return lines
}

// quoteValue quotes text when the value carries a string or an error whose
// rendering would otherwise be ambiguous to read or to parse. Other values keep
// their own rendering.
func quoteValue(value slog.Value, text string) string {
	switch value.Resolve().Any().(type) {
	case string, error, fmt.Stringer:
	default:
		return text
	}

	if text == "" || strings.ContainsAny(text, " \t\r\n\"=") {
		return strconv.Quote(text)
	}

	return text
}

// writeRow terminates the primary row and appends the continuation lines it owns.
func writeRow(row *bytes.Buffer, lines []string) {
	row.WriteByte('\n')

	for _, line := range lines {
		row.WriteString(strings.Repeat(" ", messageColumn))
		row.WriteString(continuationPrefix)
		row.WriteString(line)
		row.WriteByte('\n')
	}
}

// messageColumn is the column where a record's message begins: the time, a space,
// the padded level and a space.
const messageColumn = 20

// continuationPrefix marks a line that belongs to the record above it.
const continuationPrefix = "│ "

// color returns the ANSI sequence introducing level's colour.
func color(level slog.Level) string {
	switch {
	case level >= slog.LevelError:
		return "\x1b[31m"
	case level >= slog.LevelWarn:
		return "\x1b[33m"
	case level >= slog.LevelInfo:
		return "\x1b[32m"
	default:
		return "\x1b[90m"
	}
}

// colorEnabled reports whether out is an interactive terminal that has not opted
// out through NO_COLOR.
func colorEnabled(out io.Writer) bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}

	file, ok := out.(*os.File)
	if !ok {
		return false
	}

	info, err := file.Stat()
	if err != nil {
		return false
	}

	return info.Mode()&os.ModeCharDevice != 0
}

// pad pads s to width on the right, or on the left when right is set.
func pad(s string, width int, right bool) string {
	if len(s) >= width {
		if right {
			return s
		}
		return s + " "
	}

	fill := strings.Repeat(" ", width-len(s))
	if right {
		return fill + s
	}

	return s + fill
}

// durationString renders milliseconds the way a person reads them.
func durationString(ms float64) string {
	switch {
	case ms < 1:
		return strconv.FormatFloat(ms*1000, 'f', 0, 64) + "µs"
	case ms < 1000:
		return strconv.FormatFloat(ms, 'f', 2, 64) + "ms"
	default:
		return strconv.FormatFloat(ms/1000, 'f', 2, 64) + "s"
	}
}
