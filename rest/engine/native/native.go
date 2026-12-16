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
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

// Config holds the net/http server timeouts and header limit. Zero disables a
// timeout or leaves the net/http default for MaxHeaderBytes.
type Config struct {
	ReadTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	MaxHeaderBytes    int
}

// DefaultConfig returns the native engine defaults.
func DefaultConfig() Config {
	return Config{
		ReadTimeout:       30 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    1 << 20,
	}
}

// validate rejects negative durations and header limits.
func (c Config) validate() error {
	if c.ReadTimeout < 0 {
		return fmt.Errorf("native: ReadTimeout must not be negative")
	}
	if c.ReadHeaderTimeout < 0 {
		return fmt.Errorf("native: ReadHeaderTimeout must not be negative")
	}
	if c.WriteTimeout < 0 {
		return fmt.Errorf("native: WriteTimeout must not be negative")
	}
	if c.IdleTimeout < 0 {
		return fmt.Errorf("native: IdleTimeout must not be negative")
	}
	if c.MaxHeaderBytes < 0 {
		return fmt.Errorf("native: MaxHeaderBytes must not be negative")
	}

	return nil
}

// Standard is the built-in engine on net/http and http.ServeMux.
type Standard struct {
	mux    *http.ServeMux
	server *http.Server

	maxBodyBytes int64
}

// New builds a Standard engine with the default configuration.
func New() (engine.Engine, error) {
	return NewStandard()
}

// NewStandard builds the concrete Standard engine, for tests and for callers that
// use its http.Handler form directly. The http.Server is constructed with the
// engine, so serving and draining always share one configured instance.
func NewStandard(configure ...func(*Config)) (*Standard, error) {
	config := DefaultConfig()
	for _, apply := range configure {
		if apply != nil {
			apply(&config)
		}
	}
	if err := config.validate(); err != nil {
		return nil, err
	}

	mux := http.NewServeMux()
	return &Standard{
		mux: mux,
		server: &http.Server{
			Handler:           mux,
			ReadTimeout:       config.ReadTimeout,
			ReadHeaderTimeout: config.ReadHeaderTimeout,
			WriteTimeout:      config.WriteTimeout,
			IdleTimeout:       config.IdleTimeout,
			MaxHeaderBytes:    config.MaxHeaderBytes,
		},
	}, nil
}

// SetMaxBodyBytes implements engine.BodyLimiter. A positive limit wraps each
// request body with http.MaxBytesReader before the handler runs; zero disables
// the limit.
func (s *Standard) SetMaxBodyBytes(limit int64) error {
	if limit < 0 {
		return rest.ErrInvalidBodyLimit
	}

	s.maxBodyBytes = limit

	return nil
}

// Handle registers ep for pattern on the underlying ServeMux.
func (s *Standard) Handle(pattern engine.Pattern, ep engine.Endpoint) {
	name := pattern.Host + pattern.Path
	if pattern.Method != "" {
		name = pattern.Method + " " + name
	}

	limit := s.maxBodyBytes
	s.mux.Handle(name, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limit > 0 && r.Body != nil && r.Body != http.NoBody {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}

		adapters := nativeAdaptersPool.Get().(*nativeAdapters)
		adapters.writer.raw = w
		adapters.writer.request = r
		adapters.reader.request = r
		defer func() {
			adapters.writer = writer{}
			adapters.reader = reader{}
			nativeAdaptersPool.Put(adapters)
		}()

		run(ep, &adapters.writer, &adapters.reader)
	}))
}

// nativeAdapters holds the per-request request and response views. Reusing the
// pair keeps both interface values pointer-backed and avoids per-request
// adapter allocations.
type nativeAdapters struct {
	writer writer
	reader reader
}

var nativeAdaptersPool = sync.Pool{
	New: func() any { return new(nativeAdapters) },
}

// run invokes ep and converts the framework abort signal into net/http's abort
// sentinel. Other panics, including http.ErrAbortHandler itself, pass through.
func run(ep engine.Endpoint, w engine.ResponseWriter, r engine.RequestReader) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if cause, ok := recovered.(error); ok && errors.Is(cause, engine.ErrAbort) {
				panic(http.ErrAbortHandler)
			}
			panic(recovered)
		}
	}()

	ep(w, r)
}

// Serve runs the engine on listener.
func (s *Standard) Serve(listener net.Listener) error {
	return s.server.Serve(listener)
}

// Shutdown drains the engine.
func (s *Standard) Shutdown(ctx context.Context) error {
	return s.server.Shutdown(ctx)
}

// ServeHTTP implements http.Handler for tests and standard-library use.
func (s *Standard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
			r.MultipartForm = nil
		}
	}()

	s.mux.ServeHTTP(w, r)
}

// Handler exposes the registered routes as an http.Handler, so a caller that
// owns its own net/http server serves the same route set without Engine.Serve.
func (s *Standard) Handler() http.Handler {
	return s
}

// Close immediately closes the underlying server's listeners and connections.
func (s *Standard) Close() error {
	return s.server.Close()
}

// reader adapts *http.Request to engine.RequestReader, reading params that
// ServeMux filled with PathValue.
type reader struct {
	request *http.Request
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
// handling including temporary-file cleanup on request release. The request body
// was already bounded by the engine's MaxBytesReader, so parsing does not apply
// the limit again; maxMemory is the multipart in-memory threshold. ParseForm runs
// first so a malformed url-encoded body surfaces: ParseMultipartForm reports
// ErrNotMultipart for those bodies and would otherwise hide the parse error. A
// url-encoded body reports ErrNotMultipart from ParseMultipartForm; the parsed
// PostForm still feeds the binding, so that case is not an error.
func (r reader) ParseForm(maxMemory int64) (engine.Form, error) {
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
func (w writer) WriteString(s string) (int, error) {
	return io.WriteString(w.raw, s)
}

// CanFlush reports whether the underlying native writer supports flushing.
func (w writer) CanFlush() bool {
	if _, ok := w.raw.(http.Flusher); ok {
		return true
	}
	_, ok := w.raw.(interface{ FlushError() error })

	return ok
}

// Flush sends buffered output through the underlying native writer, including
// any flush error surfaced by net/http.
func (w writer) Flush() error {
	return http.NewResponseController(w.raw).Flush()
}

// ServeFile implements rest.FileServer through net/http, keeping its conditional
// requests, ranges and HEAD handling. Status, size and commitment stay owned by
// the core Response through the http.ResponseWriter adapter.
func (w writer) ServeFile(c *rest.Context, name string) error {
	if c.Committed() {
		return rest.ErrResponseCommitted
	}

	target := c.Response.HTTPWriter()
	if files := c.Files(); files != nil {
		http.ServeFileFS(target, w.request, files, name)
	} else {
		http.ServeFile(target, w.request, name)
	}

	if !c.Committed() {
		c.Response.WriteHeader(http.StatusOK)
	}

	return nil
}

// ServeHTTP implements rest.HandlerRunner: it runs handler through the core
// Response adapter. A handler that finishes without writing still produces a
// committed 200 reply.
func (w writer) ServeHTTP(c *rest.Context, handler http.Handler) error {
	if c.Committed() {
		return rest.ErrResponseCommitted
	}

	handler.ServeHTTP(c.Response.HTTPWriter(), w.request)

	if !c.Committed() {
		c.Response.WriteHeader(http.StatusOK)
	}

	return nil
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
