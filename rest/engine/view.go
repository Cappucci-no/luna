package engine

import (
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
)

// RequestReader is an engine's view of an incoming request. The Engine adapts its
// own request type, captures path parameters, and exposes them here, so no engine
// type leaks into the REST core.
type RequestReader interface {
	// Context returns the request's cancellation context.
	Context() context.Context

	Method() string
	// Path is the decoded request path used for routing. The returned string is
	// owned by the caller; engines may reuse their request buffers after the
	// endpoint returns.
	Path() string
	Host() string
	// RawQuery is the query string without the leading '?'.
	RawQuery() string
	// Scheme is "http" or "https".
	Scheme() string
	// RemoteAddr is the client address as the engine reports it.
	RemoteAddr() string

	Header(key string) string
	HeaderValues(key string) []string

	// Param returns a path parameter the Engine captured for the matched route.
	// The returned string is owned by the caller; engines may reuse their request
	// buffers after the endpoint returns.
	Param(name string) string

	Body() io.Reader
}

// Form is the parsed request form: text values and uploaded files.
type Form struct {
	Values url.Values
	Files  map[string][]*multipart.FileHeader
}

// FormParser is an optional capability: an engine parses forms, since form and
// multipart parsing depend on the engine's body representation. The core passes
// only maxMemory, the multipart in-memory threshold. The body limit is already
// owned by the engine's request boundary through BodyLimiter, so parsing never
// applies it a second time. A missing implementation reports ErrNotSupported
// through the core.
type FormParser interface {
	ParseForm(maxMemory int64) (Form, error)
}

// BodyLimiter is an optional engine capability. The core supplies the configured
// request body limit once, before routes are registered and served. The engine
// enforces it at its request boundary; the core never wraps the body again. Zero
// disables the limit. An invalid or unrepresentable limit is a configuration
// error returned before any route is registered.
type BodyLimiter interface {
	SetMaxBodyBytes(limit int64) error
}

// ResponseWriter is an engine's view of an outgoing response. It carries raw
// header and body writes; status, size and commitment are tracked by the REST
// core's Response. WriteString is the engine's allocation-free string path and
// must produce the same body bytes and accounting as Write.
type ResponseWriter interface {
	SetHeader(key, value string)
	AddHeader(key, value string)
	DelHeader(key string)

	WriteHeader(status int)
	io.Writer
	WriteString(string) (int, error)
}

// Flusher is an optional engine capability for sending buffered output to the
// client before the handler returns. CanFlush reports whether this connection
// actually supports flushing; Flush propagates transport failures.
type Flusher interface {
	CanFlush() bool
	Flush() error
}

// HTTPServer is an optional engine capability: the engine exposes the routes it
// registered through net/http's Handler interface, so a caller can serve them
// with any net/http based server instead of Engine.Serve. An engine that cannot
// produce such a handler omits this method, and the core reports the missing
// capability.
type HTTPServer interface {
	Handler() http.Handler
}
