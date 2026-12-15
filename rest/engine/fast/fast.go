// Package fast implements the engine contract on fasthttp with the same route
// syntax and matching rules as http.ServeMux: {$}, {name}, {name...},
// trailing-slash subtrees, host fallback, and GET also matching HEAD. It owns a
// Fiber-style route index: routes are grouped by method and by the first three
// bytes of their static path prefix, with routes that cannot be bucketed kept
// in a global candidate list.
//
// Capabilities the core cannot express on fasthttp return rest.ErrNotSupported
// instead of degrading silently:
//
//   - FileServer and HandlerRunner are available through the core's constrained
//     net/http Response adapter; fs.FS file serving uses the same path as native.
//   - Flusher is unavailable: fasthttp sends the response when the handler
//     returns; use a streamed body writer for incremental output.
package fast

import (
	"errors"
	"html"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"unsafe"

	"github.com/valyala/fasthttp"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

// Engine dispatches requests on fasthttp through its own route index.
type Engine struct {
	tree *tree
	srv  *fasthttp.Server

	mu        sync.Mutex
	stopping  bool
	listeners map[*trackedListener]struct{}
	conns     map[net.Conn]struct{}

	shutdown chan struct{}
}

// SetMaxBodyBytes implements engine.BodyLimiter. The limit is placed on the
// fasthttp server so oversized bodies are rejected while reading, before they
// reach a handler. Zero disables the framework limit; the largest int keeps
// fasthttp from imposing its own 4 MiB default.
func (e *Engine) SetMaxBodyBytes(limit int64) error {
	if limit < 0 {
		return rest.ErrInvalidBodyLimit
	}
	if int64(int(limit)) != limit {
		return errors.New("fast: request body limit is out of range")
	}

	if limit == 0 {
		e.srv.MaxRequestBodySize = int(^uint(0) >> 1)
	} else {
		e.srv.MaxRequestBodySize = int(limit)
	}

	return nil
}

// New builds a fasthttp engine. The Mux registers routes on it.
func New() (engine.Engine, error) {
	return NewEngine()
}

// NewEngine builds the concrete fasthttp engine with transport settings.
func NewEngine(configure ...func(*Config)) (*Engine, error) {
	config := DefaultConfig()
	for _, fn := range configure {
		if fn != nil {
			fn(&config)
		}
	}
	if err := config.validate(); err != nil {
		return nil, err
	}

	e := &Engine{
		tree:      newTree(),
		listeners: make(map[*trackedListener]struct{}),
		conns:     make(map[net.Conn]struct{}),
		shutdown:  make(chan struct{}, 1),
	}
	e.srv = &fasthttp.Server{
		Handler:        e.dispatch,
		ConnState:      e.connState,
		ReadTimeout:    config.ReadTimeout,
		WriteTimeout:   config.WriteTimeout,
		IdleTimeout:    config.IdleTimeout,
		ReadBufferSize: config.ReadBufferSize,
		// Multipart bodies are parsed by the form capability so the REST layer's
		// MultipartMemory threshold applies instead of fasthttp's fixed default.
		DisablePreParseMultipartForm: true,
	}

	return e, nil
}

// Handle registers ep for pattern. It panics on an invalid or conflicting
// pattern, the way http.ServeMux.Handle does.
func (e *Engine) Handle(pattern engine.Pattern, ep engine.Endpoint) {
	e.tree.add(pattern.Host, pattern.Method, pattern.Path, ep)
}

// dispatch matches one request and runs its Endpoint, or writes the engine's own
// reply the way http.ServeMux does: a path-cleaning redirect, a trailing-slash
// redirect, a 405 with Allow, or a 404.
func (e *Engine) dispatch(ctx *fasthttp.RequestCtx) {
	state := dispatchStatePool.Get().(*dispatchState)
	state.ctx = ctx
	state.method = internMethod(ctx.Method())
	state.reader.state = state
	state.writer.state = state

	defer func() {
		ctx.Request.RemoveMultipartFormFiles()
		for _, form := range state.multipartForms {
			_ = form.RemoveAll()
		}
		state.release()
	}()
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}

		if isAbort(recovered) {
			abortRequest(ctx)
			return
		}

		log.Printf("fast: recovered panic: %v\n%s", recovered, debug.Stack())
		if state.wrote {
			// Part of the response was already accepted; sending the rest would
			// turn a failed handler into a successful or corrupt reply.
			abortRequest(ctx)
			return
		}

		ctx.Response.Reset()
		ctx.Response.Header.SetContentType("text/plain; charset=utf-8")
		ctx.Response.Header.Set("X-Content-Type-Options", "nosniff")
		ctx.SetStatusCode(fasthttp.StatusInternalServerError)
		ctx.SetBodyString("Internal Server Error\n")
	}()

	method := state.method
	rawPath := transientString(ctx.URI().PathOriginal())
	if rawPath == "" {
		rawPath = "/"
	}
	path := rawPath
	if method != "CONNECT" {
		path = cleanPath(rawPath)
	}

	// Routing works on the escaped path, so an escaped slash stays inside one
	// segment. The decoded path is used for the public request view and as a
	// bucket filter; matching itself still uses the escaped segments. The path
	// remains a transient view into fasthttp's request buffer; the reader copies
	// it only when a handler observes Path.
	decodedPath := pathUnescape(path)
	state.path = decodedPath

	host := ""
	if len(e.tree.hosts) != 0 {
		host = hostOnly(string(ctx.Host()))
	}

	result := e.tree.route(host, method, path, decodedPath, state.params)

	// Mirror ServeMux's order: a trailing-slash redirect on the cleaned path
	// wins, then an unclean path redirect, then the matched endpoint.
	if path != rawPath {
		if result.redirect != "" {
			e.redirect(ctx, result.redirect, method)
			return
		}
		e.redirect(ctx, path, method)
		return
	}

	if result.ep != nil {
		state.params = result.params
		result.ep(&state.writer, &state.reader)
		return
	}

	if result.redirect != "" {
		e.redirect(ctx, result.redirect, method)
		return
	}

	ctx.Response.Header.SetContentType("text/plain; charset=utf-8")
	ctx.Response.Header.Set("X-Content-Type-Options", "nosniff")

	if len(result.allowed) > 0 {
		ctx.Response.Header.Set("Allow", strings.Join(result.allowed, ", "))
		ctx.SetStatusCode(fasthttp.StatusMethodNotAllowed)
		ctx.SetBodyString("Method Not Allowed\n")

		return
	}

	ctx.SetStatusCode(fasthttp.StatusNotFound)
	ctx.SetBodyString("404 page not found\n")
}

// dispatchState owns the transient request views and per-request allocation
// buffers. It is pooled by Engine.dispatch and must not be retained by handlers.
type dispatchState struct {
	ctx            *fasthttp.RequestCtx
	method         string
	path           string
	pathOwned      string
	pathObserved   bool
	params         []param
	wrote          bool
	multipartForms []*multipart.Form
	reader         reader
	writer         writer
}

var dispatchStatePool = sync.Pool{
	New: func() any {
		state := new(dispatchState)
		state.params = make([]param, 0, 4)
		return state
	},
}

// release clears every transient view and pooled buffer before returning the
// state to the pool; no request data may survive into the next connection.
func (s *dispatchState) release() {
	s.ctx = nil
	s.method = ""
	s.path = ""
	s.pathOwned = ""
	s.pathObserved = false
	s.wrote = false
	params := s.params[:cap(s.params)]
	for i := range params {
		params[i] = param{}
	}
	s.params = s.params[:0]
	forms := s.multipartForms[:cap(s.multipartForms)]
	for i := range forms {
		forms[i] = nil
	}
	s.multipartForms = s.multipartForms[:0]
	s.reader.state = nil
	s.writer.state = nil
	dispatchStatePool.Put(s)
}

// transientString makes a read-only transient view of b. The view is valid only
// while b's owner (a fasthttp request) keeps it alive; public reader accessors
// copy it before returning it to user code.
func transientString(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// internMethod returns an owned string for the standard HTTP methods and a
// copied string for extension methods. The transient view used for the switch
// is never returned.
func internMethod(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	method := transientString(b)
	switch method {
	case "GET":
		return "GET"
	case "HEAD":
		return "HEAD"
	case "POST":
		return "POST"
	case "PUT":
		return "PUT"
	case "PATCH":
		return "PATCH"
	case "DELETE":
		return "DELETE"
	case "OPTIONS":
		return "OPTIONS"
	case "CONNECT":
		return "CONNECT"
	case "TRACE":
		return "TRACE"
	default:
		return strings.Clone(method)
	}
}

// isAbort reports whether a recovered value asks the engine to terminate the
// connection without sending a response.
func isAbort(value any) bool {
	cause, ok := value.(error)
	if !ok {
		return false
	}

	return errors.Is(cause, engine.ErrAbort) || cause == http.ErrAbortHandler
}

// abortRequest is fasthttp's equivalent of an aborted response: discard the
// buffered reply, hijack the connection without writing, and close it.
func abortRequest(ctx *fasthttp.RequestCtx) {
	ctx.HijackSetNoResponse(true)
	ctx.Hijack(func(conn net.Conn) { _ = conn.Close() })
}

// redirect sends the ServeMux-style temporary redirect to target, which is an
// escaped path. The query is appended unchanged.
func (e *Engine) redirect(ctx *fasthttp.RequestCtx, target, method string) {
	location := redirectLocation(target, string(ctx.URI().QueryString()))
	ctx.Response.Header.Set("Location", location)
	ctx.SetStatusCode(fasthttp.StatusTemporaryRedirect)
	if method == "GET" {
		ctx.Response.Header.SetContentType("text/html; charset=utf-8")
		ctx.SetBodyString("<a href=\"" + html.EscapeString(location) + "\">Temporary Redirect</a>.\n\n")
	}
}

// redirectLocation keeps the escaped path's segment boundaries while escaping
// raw non-ASCII bytes the way http.Redirect does.
func redirectLocation(target, query string) string {
	decoded, err := url.PathUnescape(target)
	if err != nil {
		if query != "" {
			target += "?" + query
		}
		return hexEscapeNonASCII(target)
	}

	location := (&url.URL{Path: decoded, RawPath: target, RawQuery: query}).String()
	return hexEscapeNonASCII(location)
}

func hexEscapeNonASCII(s string) string {
	hex := "0123456789ABCDEF"
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			var b strings.Builder
			b.Grow(len(s) + 2)
			b.WriteString(s[:i])
			for ; i < len(s); i++ {
				if s[i] < 0x80 {
					b.WriteByte(s[i])
					continue
				}
				b.WriteByte('%')
				b.WriteByte(hex[s[i]>>4])
				b.WriteByte(hex[s[i]&0x0f])
			}
			return b.String()
		}
	}
	return s
}

// hostOnly drops the port from a Host header so patterns match by name.
func hostOnly(host string) string {
	if !strings.Contains(host, ":") {
		return host
	}
	if name, _, err := net.SplitHostPort(host); err == nil {
		return name
	}

	return host
}

// route is one dispatch lookup: the endpoint to run, its captured params, a
// trailing-slash redirect target, or the methods allowed when the path matched
// but the method did not.
type route struct {
	ep       engine.Endpoint
	params   []param
	allowed  []string
	redirect string
}

// param is one captured path parameter.
type param struct {
	name  string
	value string
	owned bool
}
