// Package native implements the engine contract on net/http and http.ServeMux. It
// is the default engine: net/http serves the protocol, ServeMux matches patterns,
// fills PathValue and owns 404/405 replies, and each matched request runs the
// Endpoint through the adapters in this package.
//
// The package depends on the REST core only to register routes and to implement
// its optional capabilities; the core never imports it.
package native

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

// Standard is the built-in engine on net/http and http.ServeMux.
type Standard struct {
	mux    *http.ServeMux
	server *http.Server

	maxBodyBytes int64
}

// New builds a Standard engine. The Mux registers routes on it, so construction
// takes no arguments and cannot fail.
func New() (engine.Engine, error) {
	return NewStandard(), nil
}

// NewStandard builds the concrete Standard engine, for tests and for callers that
// use its http.Handler form directly.
func NewStandard() *Standard {
	return &Standard{mux: http.NewServeMux()}
}

// SetMaxBodyBytes implements engine.BodyLimiter. A positive limit wraps each
// request body with http.MaxBytesReader before the handler runs; zero disables
// the limit.
func (s *Standard) SetMaxBodyBytes(limit int64) {
	s.maxBodyBytes = limit
}

// Handle registers ep for pattern on the underlying ServeMux.
func (s *Standard) Handle(pattern engine.Pattern, ep engine.Endpoint) error {
	name := pattern.Host + pattern.Path
	if pattern.Method != "" {
		name = pattern.Method + " " + name
	}

	limit := s.maxBodyBytes
	s.mux.Handle(name, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limit > 0 {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}

		ep(writer{raw: w, request: r}, reader{request: r, raw: w})
	}))

	return nil
}

// Serve runs the engine on listener.
func (s *Standard) Serve(listener net.Listener) error {
	return s.httpServer().Serve(listener)
}

// Shutdown drains the engine.
func (s *Standard) Shutdown(ctx context.Context) error {
	return s.httpServer().Shutdown(ctx)
}

// ServeHTTP implements http.Handler for tests and standard-library use.
func (s *Standard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// httpServer returns the http.Server, creating it on first use.
func (s *Standard) httpServer() *http.Server {
	if s.server == nil {
		s.server = &http.Server{Handler: s.mux}
	}

	return s.server
}

// reader adapts *http.Request to engine.RequestReader, reading params that
// ServeMux filled with PathValue.
type reader struct {
	request *http.Request
	raw     http.ResponseWriter
}

func (r reader) Context() context.Context { return r.request.Context() }
func (r reader) Method() string           { return r.request.Method }
func (r reader) Path() string             { return r.request.URL.Path }
func (r reader) Host() string             { return r.request.Host }
func (r reader) RawQuery() string         { return r.request.URL.RawQuery }
func (r reader) RemoteAddr() string       { return r.request.RemoteAddr }
func (r reader) Header(key string) string { return r.request.Header.Get(key) }
func (r reader) HeaderValues(key string) []string {
	return r.request.Header.Values(key)
}
func (r reader) Param(name string) string { return r.request.PathValue(name) }
func (r reader) Body() io.Reader          { return r.request.Body }

func (r reader) Scheme() string {
	if r.request.TLS != nil {
		return "https"
	}

	return "http"
}

// ParseForm implements engine.FormParser through net/http, keeping its multipart
// handling including temporary-file cleanup on request release. maxBytes wraps
// the body before any parsing, so an oversized form fails with *http.MaxBytesError
// (413 through the binder); maxMemory is the multipart in-memory threshold.
// ParseForm runs first so a malformed url-encoded body surfaces:
// ParseMultipartForm reports ErrNotMultipart for those bodies and would otherwise
// hide the parse error. A url-encoded body reports ErrNotMultipart from
// ParseMultipartForm; the parsed PostForm still feeds the binding, so that case
// is not an error.
func (r reader) ParseForm(maxBytes, maxMemory int64) (engine.Form, error) {
	if maxBytes > 0 {
		r.request.Body = http.MaxBytesReader(r.raw, r.request.Body, maxBytes)
	}

	if err := r.request.ParseForm(); err != nil {
		return engine.Form{}, err
	}

	err := r.request.ParseMultipartForm(maxMemory)
	if err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return engine.Form{}, err
	}

	form := engine.Form{Values: r.request.PostForm}
	if multipartForm := r.request.MultipartForm; multipartForm != nil {
		form.Values = url.Values(multipartForm.Value)
		form.Files = multipartForm.File
	}

	return form, nil
}

// writer adapts http.ResponseWriter to engine.ResponseWriter and carries the
// request, so the net/http-backed capabilities below need no exported native
// accessors on the core contracts.
type writer struct {
	raw     http.ResponseWriter
	request *http.Request
}

func (w writer) SetHeader(key, value string) { w.raw.Header().Set(key, value) }
func (w writer) AddHeader(key, value string) { w.raw.Header().Add(key, value) }
func (w writer) DelHeader(key string)        { w.raw.Header().Del(key) }
func (w writer) WriteHeader(status int)      { w.raw.WriteHeader(status) }
func (w writer) Write(p []byte) (int, error) { return w.raw.Write(p) }

// ServeFile implements rest.FileServer through net/http, keeping its conditional
// requests, ranges and HEAD handling. The reply is tracked as committed once
// net/http starts writing.
func (w writer) ServeFile(c *rest.Context, name string) error {
	if c.Committed() {
		return rest.ErrResponseCommitted
	}

	c.Response.PublishHeaders()

	recorder := newRecorder(w.raw)
	if files := c.Files(); files != nil {
		http.ServeFileFS(recorder, w.request, files, name)
	} else {
		http.ServeFile(recorder, w.request, name)
	}

	c.Response.Commit(recorder.status(), recorder.written)

	return nil
}

// ServeHTTP implements rest.HandlerRunner: it runs handler on the native request
// and writer, then reports the status and size it produced so the reply stays
// tracked. A handler that writes nothing is still treated as the final reply.
func (w writer) ServeHTTP(c *rest.Context, handler http.Handler) error {
	if c.Committed() {
		return rest.ErrResponseCommitted
	}

	c.Response.PublishHeaders()

	recorder := newRecorder(w.raw)
	handler.ServeHTTP(recorder, w.request)

	c.Response.Commit(recorder.status(), recorder.written)

	return nil
}

// Flush implements rest.Flusher when the underlying writer supports flushing.
func (w writer) Flush() {
	if flusher, ok := w.raw.(http.Flusher); ok {
		flusher.Flush()
	}
}

// recorder observes what net/http or a wrapped handler writes.
type recorder struct {
	http.ResponseWriter

	code    int
	written int64
}

// newRecorder wraps raw so net/http helpers and standard handlers keep their
// optional interfaces through Unwrap.
func newRecorder(raw http.ResponseWriter) *recorder {
	return &recorder{ResponseWriter: raw}
}

func (w *recorder) WriteHeader(status int) {
	if w.code == 0 {
		w.code = status
	}

	w.ResponseWriter.WriteHeader(status)
}

func (w *recorder) Write(data []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}

	n, err := w.ResponseWriter.Write(data)
	w.written += int64(n)

	return n, err
}

// Flush forwards to the wrapped writer so streaming stays intact.
func (w *recorder) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap exposes the wrapped writer to http.ResponseController.
func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// status reports the written status, defaulting to 200 as net/http does.
func (w *recorder) status() int {
	if w.code == 0 {
		return http.StatusOK
	}

	return w.code
}

// ensure the adapters satisfy the contracts they mirror.
var (
	_ engine.RequestReader  = reader{}
	_ engine.ResponseWriter = writer{}
	_ engine.FormParser     = reader{}
	_ engine.BodyLimiter    = (*Standard)(nil)
	_ rest.FileServer       = writer{}
	_ rest.HandlerRunner    = writer{}
	_ rest.Flusher          = writer{}
	_ engine.Engine         = (*Standard)(nil)
)
