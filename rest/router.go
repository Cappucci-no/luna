package rest

import (
	"net/http"
	"slices"
	"strings"
)

type (
	// Router collects route declarations and scopes them by prefix, host, name and
	// middleware. All scoping happens at registration; requests never walk it.
	// Derived scopes share the same route table.
	Router struct {
		table *table
		scope scope
	}

	// table belongs to all routers derived from the same root.
	table struct {
		mux    *Mux
		routes []*Route
		sealed bool
	}

	// scope holds the attributes inherited by new routes.
	scope struct {
		prefix string
		names  string
		host   string
		chain  Chain
	}

	// Route configures one registration before requests are served.
	Route struct {
		pattern Pattern
		name    string
		names   string
		handler Handler
		chain   Chain
	}
)

// NewRouter returns the Mux's registration Router.
func (m *Mux) NewRouter() *Router {
	return m.Router
}

// Name sets the route's name, prepending the scope's name prefix.
func (r *Route) Name(name string) *Route {
	r.name = r.names + name

	return r
}

// Middleware adds middleware to this route only.
func (r *Route) Middleware(middleware ...Middleware) *Route {
	r.chain.Append(middleware...)

	return r
}

// Prefix returns a derived scope with prefix appended to the path prefix.
func (r *Router) Prefix(prefix string) *Router {
	rr := *r
	rr.scope.prefix += strings.TrimRight(prefix, "/")

	return &rr
}

// Name returns a derived scope that prepends prefix verbatim to route names.
func (r *Router) Name(prefix string) *Router {
	rr := *r
	rr.scope.names += prefix

	return &rr
}

// Host returns a derived scope restricted to host, a hostname without scheme,
// path or port.
func (r *Router) Host(host string) *Router {
	rr := *r
	rr.scope.host = host

	return &rr
}

// Middleware returns an independent scope without mutating r. Only routes
// registered through that scope receive these middleware.
func (r *Router) Middleware(middleware ...Middleware) *Router {
	rr := *r
	rr.scope.chain = slices.Concat(r.scope.chain, middleware)

	return &rr
}

// Group passes the current router to f, which adds routes to this scope.
func (r *Router) Group(f func(*Router)) {
	f(r)
}

// Method registers a route for method and pattern. An empty method matches every
// method.
func (r *Router) Method(method, pattern string, handler Handler) *Route {
	if r.table.sealed {
		panic("rest: routes must be registered before the engine is built")
	}

	route := &Route{
		pattern: Pattern{Method: method, Host: r.scope.host, Path: r.scope.prefix + pattern},
		names:   r.scope.names,
		handler: handler,
		chain:   slices.Clip(r.scope.chain),
	}

	r.table.routes = append(r.table.routes, route)

	return route
}

func (r *Router) Get(pattern string, handler Handler) *Route {
	return r.Method(http.MethodGet, pattern, handler)
}

func (r *Router) Post(pattern string, handler Handler) *Route {
	return r.Method(http.MethodPost, pattern, handler)
}

func (r *Router) Put(pattern string, handler Handler) *Route {
	return r.Method(http.MethodPut, pattern, handler)
}

func (r *Router) Patch(pattern string, handler Handler) *Route {
	return r.Method(http.MethodPatch, pattern, handler)
}

func (r *Router) Delete(pattern string, handler Handler) *Route {
	return r.Method(http.MethodDelete, pattern, handler)
}

func (r *Router) Head(pattern string, handler Handler) *Route {
	return r.Method(http.MethodHead, pattern, handler)
}

func (r *Router) Options(pattern string, handler Handler) *Route {
	return r.Method(http.MethodOptions, pattern, handler)
}

func (r *Router) Connect(pattern string, handler Handler) *Route {
	return r.Method(http.MethodConnect, pattern, handler)
}

func (r *Router) Trace(pattern string, handler Handler) *Route {
	return r.Method(http.MethodTrace, pattern, handler)
}

// Any registers pattern for every method.
func (r *Router) Any(pattern string, handler Handler) *Route {
	return r.Method("", pattern, handler)
}

// Handle registers a standard handler that runs after middleware returns. The
// serving Engine must implement HandlerRunner.
func (r *Router) Handle(pattern string, handler http.Handler) *Route {
	return r.Any(pattern, WrapHandler(handler))
}

// HandleFunc registers a standard handler function; the serving Engine must
// implement HandlerRunner.
func (r *Router) HandleFunc(pattern string, handler http.HandlerFunc) *Route {
	return r.Any(pattern, WrapHandlerFunc(handler))
}
