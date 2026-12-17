package rest

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

type (
	Router struct {
		table *table
		scope scope
	}

	table struct {
		routes []*Route
		sealed bool
	}

	scope struct {
		prefix  string
		host    string
		chain   Chain
		timeout *time.Duration
		limits  Limits
	}

	Route struct {
		pattern Pattern
		handler Handler
		chain   Chain
		timeout *time.Duration
		limits  Limits
	}
)

func (r *Route) Middleware(middleware ...Middleware) *Route {
	r.chain.Append(middleware...)

	return r
}

func (r *Route) Timeout(timeout time.Duration) *Route {
	r.timeout = &timeout

	return r
}

func (r *Route) Limits(limits Limits) *Route {
	r.limits = limits

	return r
}

func (r *Router) Prefix(prefix string) *Router {
	rr := *r
	rr.scope.prefix += strings.TrimRight(prefix, "/")

	return &rr
}

func (r *Router) Host(host string) *Router {
	rr := *r
	rr.scope.host = host

	return &rr
}

func (r *Router) Middleware(middleware ...Middleware) *Router {
	rr := *r
	rr.scope.chain = slices.Concat(r.scope.chain, middleware)

	return &rr
}

func (r *Router) Timeout(timeout time.Duration) *Router {
	rr := *r
	rr.scope.timeout = &timeout

	return &rr
}

func (r *Router) Limits(limits Limits) *Router {
	rr := *r
	rr.scope.limits = limits

	return &rr
}

func (r *Router) Group(f func(*Router)) {
	f(r)
}

func (r *Router) Method(method, path string, handler Handler) *Route {
	if r.table.sealed {
		panic("rest: routes must be registered before the first request")
	}

	route := &Route{
		pattern: Pattern{Method: method, Host: r.scope.host, Path: r.scope.prefix + path},
		handler: handler,
		chain:   slices.Clip(r.scope.chain),
		timeout: r.scope.timeout,
		limits:  r.scope.limits,
	}

	r.table.routes = append(r.table.routes, route)

	return route
}

func (r *Router) Get(path string, handler Handler) *Route {
	return r.Method(http.MethodGet, path, handler)
}

func (r *Router) Post(path string, handler Handler) *Route {
	return r.Method(http.MethodPost, path, handler)
}

func (r *Router) Put(path string, handler Handler) *Route {
	return r.Method(http.MethodPut, path, handler)
}

func (r *Router) Patch(path string, handler Handler) *Route {
	return r.Method(http.MethodPatch, path, handler)
}

func (r *Router) Delete(path string, handler Handler) *Route {
	return r.Method(http.MethodDelete, path, handler)
}

func (r *Router) Head(path string, handler Handler) *Route {
	return r.Method(http.MethodHead, path, handler)
}

func (r *Router) Options(path string, handler Handler) *Route {
	return r.Method(http.MethodOptions, path, handler)
}

func (r *Router) Connect(path string, handler Handler) *Route {
	return r.Method(http.MethodConnect, path, handler)
}

func (r *Router) Trace(path string, handler Handler) *Route {
	return r.Method(http.MethodTrace, path, handler)
}

func (r *Router) Any(path string, handler Handler) *Route {
	return r.Method("", path, handler)
}

func (r *Router) Handle(path string, handler http.Handler) *Route {
	return r.Any(path, WrapHandler(handler))
}

func (r *Router) HandleFunc(path string, handler http.HandlerFunc) *Route {
	return r.Any(path, WrapHandlerFunc(handler))
}

type Pattern struct {
	Method string
	Host   string
	Path   string
}

func (p Pattern) String() string {
	target := p.Host + p.Path
	if p.Method == "" {
		return target
	}

	return p.Method + " " + target
}
