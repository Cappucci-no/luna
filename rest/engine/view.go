package engine

import (
	"context"
	"io"
	"mime/multipart"
	"net/url"
)

// RequestReader is an engine's view of an incoming request. The Engine adapts its
// own request type, captures path parameters, and exposes them here, so no engine
// type leaks into the REST core.
type RequestReader interface {
	// Context returns the request's cancellation context.
	Context() context.Context

	Method() string
	// Path is the decoded request path used for routing.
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
// the configured body limit and multipart memory threshold; the engine enforces
// maxBytes while reading the body and maxMemory when buffering uploaded files.
// A missing implementation reports ErrNotSupported through the core.
type FormParser interface {
	ParseForm(maxBytes, maxMemory int64) (Form, error)
}

// BodyLimiter is an optional engine capability. The core supplies the configured
// request body limit before serving so engines that buffer entire request bodies
// can enforce the limit while reading, before the body reaches a handler. Zero
// disables the limit.
type BodyLimiter interface {
	SetMaxBodyBytes(limit int64)
}

// ResponseWriter is an engine's view of an outgoing response. It carries raw
// header and body writes; status, size and commitment are tracked by the REST
// core's Response, so no extra wrapper type is needed.
type ResponseWriter interface {
	SetHeader(key, value string)
	AddHeader(key, value string)
	DelHeader(key string)

	WriteHeader(status int)
	io.Writer
}
