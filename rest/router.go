package rest

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

type (
	// Router collects route declarations and scopes them by prefix, host, name,
	// middleware, timeout and limits. All scoping happens at registration; requests
	// never walk it.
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
		prefix  string
		names   string
		host    string
		chain   Chain
		timeout *time.Duration
		limits  Limits
	}

	// Route configures one registration before requests are served.
	Route struct {
		pattern Pattern
		name    string
		names   string
		handler Handler
		chain   Chain
		timeout *time.Duration
		limits  Limits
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

// Timeout overrides Config.Timeout for this route. Zero disables the deadline,
// which a streaming reply needs. The handler must return once its context is done:
// Go cannot interrupt a handler that ignores the context.
func (r *Route) Timeout(timeout time.Duration) *Route {
	r.timeout = &timeout

	return r
}

// Limits overrides the Config.Limits fields this route names. A field left at zero
// keeps the configured limit; NoLimit disables it for this route.
func (r *Route) Limits(limits Limits) *Route {
	r.limits = limits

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

// Timeout returns a derived scope whose routes override Config.Timeout.
func (r *Router) Timeout(timeout time.Duration) *Router {
	rr := *r
	rr.scope.timeout = &timeout

	return &rr
}

// Limits returns a derived scope whose routes override the named Config.Limits
// fields.
func (r *Router) Limits(limits Limits) *Router {
	rr := *r
	rr.scope.limits = limits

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
		panic("rest: routes must be registered before the first request")
	}

	route := &Route{
		pattern: Pattern{Method: method, Host: r.scope.host, Path: r.scope.prefix + pattern},
		names:   r.scope.names,
		handler: handler,
		chain:   slices.Clip(r.scope.chain),
		timeout: r.scope.timeout,
		limits:  r.scope.limits,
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

// Handle registers a standard handler that runs after middleware returns, with the
// Reply in this Context backing it.
func (r *Router) Handle(pattern string, handler http.Handler) *Route {
	return r.Any(pattern, WrapHandler(handler))
}

// HandleFunc registers a standard handler function.
func (r *Router) HandleFunc(pattern string, handler http.HandlerFunc) *Route {
	return r.Any(pattern, WrapHandlerFunc(handler))
}
