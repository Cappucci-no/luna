// Package fast implements the engine contract on fasthttp, trading net/http's
// standard semantics for throughput. It owns a Fiber-style route index: routes
// are grouped by method and by the first three bytes of their static path
// prefix, with routes that cannot be bucketed kept in a global candidate list.
// Pattern syntax follows http.ServeMux: {$}, {name}, {name...}, trailing-slash
// subtrees, host fallback, and GET also matching HEAD.
//
// Capabilities the core cannot express on fasthttp return rest.ErrNotSupported
// instead of degrading silently:
//
//   - FileServer is available for OS paths (fasthttp.ServeFile) but not for an
//     fs.FS, because fasthttp serves files by path.
//   - HandlerRunner is unavailable: fasthttp has no http.Handler.
//   - Flusher is unavailable: fasthttp sends the response when the handler
//     returns; use a streamed body writer for incremental output.
package fast

import (
	"context"
	"html"
	"net"
	"strings"

	"github.com/valyala/fasthttp"

	"github.com/Cappucci-no/luna/rest/engine"
)

// Engine dispatches requests on fasthttp through its own route index.
type Engine struct {
	tree *tree
	srv  *fasthttp.Server

	maxBodyBytes int64
}

// SetMaxBodyBytes implements engine.BodyLimiter. The limit is placed on the
// fasthttp server so oversized bodies are rejected while reading, before they
// reach a handler; ParseForm enforces the same limit for requests dispatched
// directly. Zero disables the framework limit.
func (e *Engine) SetMaxBodyBytes(limit int64) {
	e.maxBodyBytes = limit
}

// New builds a fasthttp engine. The Mux registers routes on it, so construction
// takes no arguments and cannot fail.
func New() (engine.Engine, error) {
	return NewEngine(), nil
}

// NewEngine builds the concrete fasthttp engine, for tests and for callers that
// need its route index directly.
func NewEngine() *Engine {
	return &Engine{tree: newTree()}
}

// Handle registers ep for pattern. It panics on an invalid or conflicting
// pattern, the way http.ServeMux.Handle does.
func (e *Engine) Handle(pattern engine.Pattern, ep engine.Endpoint) error {
	e.tree.add(pattern.Host, pattern.Method, pattern.Path, ep)

	return nil
}

// Serve runs the engine on listener.
func (e *Engine) Serve(listener net.Listener) error {
	return e.server().Serve(listener)
}

// Shutdown drains active requests.
func (e *Engine) Shutdown(ctx context.Context) error {
	return e.server().ShutdownWithContext(ctx)
}

// server returns the fasthttp server, creating it on first use.
func (e *Engine) server() *fasthttp.Server {
	if e.srv == nil {
		e.srv = &fasthttp.Server{Handler: e.dispatch}
		if e.maxBodyBytes > 0 {
			e.srv.MaxRequestBodySize = int(min(e.maxBodyBytes, int64(^uint(0)>>1)))
		}
	}

	return e.srv
}

// dispatch matches one request and runs its Endpoint, or writes the engine's own
// reply the way http.ServeMux does: a trailing-slash redirect, a 405 with Allow,
// or a 404.
func (e *Engine) dispatch(ctx *fasthttp.RequestCtx) {
	path := string(ctx.URI().Path())
	method := string(ctx.Method())
	result := e.tree.route(hostOnly(string(ctx.Host())), method, path)

	if result.matched {
		result.ep(writer{ctx: ctx}, reader{ctx: ctx, params: result.params})
		return
	}

	if result.redirect != "" {
		target := result.redirect
		if query := string(ctx.URI().QueryString()); query != "" {
			target += "?" + query
		}
		ctx.Response.Header.Set("Location", target)
		if method == "GET" || method == "HEAD" {
			ctx.Response.Header.SetContentType("text/html; charset=utf-8")
		}
		ctx.SetStatusCode(fasthttp.StatusTemporaryRedirect)
		if method == "GET" {
			ctx.SetBodyString("<a href=\"" + html.EscapeString(target) + "\">Temporary Redirect</a>.\n\n")
		}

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
	matched  bool
}

// param is one captured path parameter.
type param struct {
	name  string
	value string
}
