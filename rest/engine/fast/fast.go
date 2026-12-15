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
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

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

// New builds a fasthttp engine. The Mux registers routes on it, so construction
// takes no arguments and cannot fail.
func New() (engine.Engine, error) {
	return NewEngine(), nil
}

// NewEngine builds the concrete fasthttp engine, for tests and for callers that
// need its route index directly.
func NewEngine() *Engine {
	e := &Engine{
		tree:      newTree(),
		listeners: make(map[*trackedListener]struct{}),
		conns:     make(map[net.Conn]struct{}),
		shutdown:  make(chan struct{}, 1),
	}
	e.srv = &fasthttp.Server{
		Handler:   e.dispatch,
		ConnState: e.connState,
	}

	return e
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
	defer func() {
		if recovered := recover(); recovered != nil {
			if cause, ok := recovered.(error); ok &&
				(errors.Is(cause, engine.ErrAbort) || cause == http.ErrAbortHandler) {
				// fasthttp has no per-request abort sentinel. Hijacking with no
				// response and closing the connection is its equivalent: the
				// buffered reply is not sent and no further request is served.
				ctx.HijackSetNoResponse(true)
				ctx.Hijack(func(conn net.Conn) { _ = conn.Close() })
				return
			}
			panic(recovered)
		}
	}()

	method := string(ctx.Method())
	rawPath := string(ctx.URI().PathOriginal())
	if rawPath == "" {
		rawPath = "/"
	}
	path := rawPath
	if method != "CONNECT" {
		path = cleanPath(rawPath)
	}

	// Routing works on the escaped path, so an escaped slash stays inside one
	// segment. The decoded path is used for the public request view and as a
	// bucket filter; matching itself still uses the escaped segments.
	decodedPath := pathUnescape(path)

	host := ""
	if len(e.tree.hosts) != 0 {
		host = hostOnly(string(ctx.Host()))
	}

	result := e.tree.route(host, method, path, decodedPath)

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
		result.ep(writer{ctx: ctx}, reader{ctx: ctx, params: result.params, method: method, path: decodedPath})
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
}
