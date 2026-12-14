package rest

import (
	"net/http"
	"slices"
	"strings"
)

// Engine registers ServeMux-compatible patterns and dispatches requests.
// Use a fresh engine dedicated to one Kernel and register through Router.
// It must support concurrent requests, fill PathValue and Pattern on the
// original request, and pass the original writer and request to matched handlers.
// It produces standard 404/405 responses (including Allow) and redirects for
// routing misses. Request middleware belongs on Router, outside the matching adapter.
type Engine interface {
	http.Handler
	Handle(pattern string, handler http.Handler)
}

var _ Engine = (*http.ServeMux)(nil)

type (
	// Router registers routes on a Kernel. Derived scopes share the same route table.
	Router struct {
		table *table
		scope scope
	}

	// table belongs to all routers derived from the same root.
	table struct {
		engine Engine
		routes []*Route
	}

	// scope holds the attributes inherited by new routes.
	scope struct {
		pathPrefix string
		namePrefix string
		host       string
		chain      Chain
	}
)

type (
	// RouteInfo describes one registered route.
	RouteInfo struct {
		Name   string
		Method string
		Host   string
		Path   string
	}

	// Route configures one registration before requests are served.
	Route struct {
		info       RouteInfo
		namePrefix string
		handler    Handler
		chain      Chain
	}
)

// Name sets the route's name, prepending the scope's name prefix.
func (r *Route) Name(name string) *Route {
	r.info.Name = r.namePrefix + name

	return r
}

// Middleware adds middleware to this route only.
func (r *Route) Middleware(middleware ...Middleware) *Route {
	r.chain.Append(middleware...)

	return r
}

// Info returns a copy of the route metadata.
func (r *Route) Info() RouteInfo { return r.info }

// Prefix returns a derived scope with prefix appended to the path prefix.
func (r *Router) Prefix(prefix string) *Router {
	rr := *r
	rr.scope.pathPrefix += strings.TrimRight(prefix, "/")

	return &rr
}

// Name returns a derived scope that prepends prefix verbatim to route names.
func (r *Router) Name(prefix string) *Router {
	rr := *r
	rr.scope.namePrefix += prefix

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
// registered through that scope receive these middleware. Global middleware
// belong in Options.Middleware.
func (r *Router) Middleware(middleware ...Middleware) *Router {
	rr := *r
	rr.scope.chain = slices.Concat(r.scope.chain, middleware)

	return &rr
}

// Group passes the current router to f, which adds routes to this scope.
func (r *Router) Group(f func(*Router)) {
	f(r)
}

// Method registers a ServeMux path pattern. Empty method matches all methods.
// The engine owns pattern validation and conflicts; ServeMux panics on either.
func (r *Router) Method(method, pattern string, handler Handler) *Route {
	route := &Route{
		info:       RouteInfo{Method: method, Host: r.scope.host, Path: r.scope.pathPrefix + pattern},
		namePrefix: r.scope.namePrefix,
		handler:    handler,
		// Share scope middleware until this route appends its own.
		chain: slices.Clip(r.scope.chain),
	}

	route.register(r.table.engine)

	r.table.routes = append(r.table.routes, route)

	return route
}

// register binds the route on engine, recording the handler on match.
func (r *Route) register(engine Engine) {
	pattern := r.info.Host + r.info.Path
	if r.info.Method != "" {
		pattern = r.info.Method + " " + pattern
	}

	engine.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.(*engineWriter).match.handler = r.handler
	}))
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

// Handle registers a standard handler that runs after middleware returns.
func (r *Router) Handle(pattern string, handler http.Handler) *Route {
	return r.Any(pattern, WrapHandler(handler))
}

// HandleFunc registers a standard handler function.
func (r *Router) HandleFunc(pattern string, handler http.HandlerFunc) *Route {
	return r.Any(pattern, WrapHandlerFunc(handler))
}

// Routes returns a copy of every registered route's metadata.
func (r *Router) Routes() []RouteInfo {
	routes := make([]RouteInfo, len(r.table.routes))
	for i, route := range r.table.routes {
		routes[i] = route.info
	}

	return routes
}

// Walk visits each route's metadata in registration order until f returns an
// error.
func (r *Router) Walk(f func(RouteInfo) error) error {
	for _, route := range r.table.routes {
		if err := f(route.info); err != nil {
			return err
		}
	}

	return nil
}
