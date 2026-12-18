package rest

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type (
	// Router declares and compiles routes. It has no reference to a Kernel or
	// an HTTP server.
	Router struct {
		table *table
		scope scope
	}

	table struct {
		routes  []*Route
		names   map[string]*Route
		sealed  bool
		handler Handler
		mu      sync.Mutex
	}

	scope struct {
		prefix  string
		host    string
		names   string
		chain   Chain
		timeout *time.Duration
		limits  Limits
	}

	// Route is the structured metadata for one registered endpoint.
	Route struct {
		pattern Pattern
		name    string
		names   string
		handler Handler
		chain   Chain
		limits  Limits
		timeout *time.Duration
		table   *table
	}
)

// NewRouter returns an empty route table.
func NewRouter() *Router {
	return &Router{table: new(table)}
}

// Name assigns a name to the route, prefixed by any enclosing Router.Name scope.
func (r *Route) Name(name string) *Route {
	r.mutate(func() {
		r.name = r.names + name
	})

	return r
}

func (r *Route) Middleware(middleware ...Middleware) *Route {
	r.mutate(func() {
		r.chain.Append(middleware...)
	})

	return r
}

func (r *Route) Timeout(timeout time.Duration) *Route {
	r.mutate(func() {
		r.timeout = &timeout
	})

	return r
}

func (r *Route) Limits(limits Limits) *Route {
	r.mutate(func() {
		r.limits = limits
	})

	return r
}

func (r *Route) mutate(fn func()) {
	if r.table == nil {
		fn()

		return
	}

	r.table.mu.Lock()
	defer r.table.mu.Unlock()
	if r.table.sealed {
		panic("rest: routes must be registered before Router.Handler freezes the table")
	}
	fn()
}

func (r *Router) Prefix(prefix string) *Router {
	r.assertOpen()
	rr := *r
	rr.scope.prefix += strings.TrimRight(prefix, "/")

	return &rr
}

func (r *Router) Host(host string) *Router {
	r.assertOpen()
	rr := *r
	rr.scope.host = host

	return &rr
}

// Name scopes names assigned to routes declared inside the returned Router.
func (r *Router) Name(name string) *Router {
	r.assertOpen()
	rr := *r
	rr.scope.names += name

	return &rr
}

func (r *Router) Middleware(middleware ...Middleware) *Router {
	r.assertOpen()
	rr := *r
	rr.scope.chain = slices.Concat(r.scope.chain, middleware)

	return &rr
}

func (r *Router) Timeout(timeout time.Duration) *Router {
	r.assertOpen()
	rr := *r
	rr.scope.timeout = &timeout

	return &rr
}

func (r *Router) Limits(limits Limits) *Router {
	r.assertOpen()
	rr := *r
	rr.scope.limits = limits

	return &rr
}

func (r *Router) Group(f func(*Router)) {
	f(r)
}

func (r *Router) Method(method, path string, handler Handler) *Route {
	if r.table == nil {
		panic("rest: router must be created with rest.NewRouter")
	}

	r.table.mu.Lock()
	defer r.table.mu.Unlock()
	if r.table.sealed {
		panic("rest: routes must be registered before Router.Handler freezes the table")
	}

	method = strings.ToUpper(strings.TrimSpace(method))
	route := &Route{
		pattern: Pattern{
			Method: method,
			Host:   r.scope.host,
			Path:   joinRoutePath(r.scope.prefix, path),
		},
		names:   r.scope.names,
		handler: handler,
		chain:   slices.Clip(r.scope.chain),
		timeout: r.scope.timeout,
		limits:  r.scope.limits,
		table:   r.table,
	}

	r.table.routes = append(r.table.routes, route)

	return route
}

func (r *Router) assertOpen() {
	if r.table == nil {
		panic("rest: router must be created with rest.NewRouter")
	}

	r.table.mu.Lock()
	defer r.table.mu.Unlock()
	if r.table.sealed {
		panic("rest: routes must be registered before Router.Handler freezes the table")
	}
}

func joinRoutePath(prefix, path string) string {
	switch {
	case path == "" && prefix == "":
		return "/"
	case path == "":
		return prefix
	case prefix == "" && strings.HasPrefix(path, "/"):
		return path
	case prefix == "":
		return "/" + path
	case strings.HasPrefix(path, "/"):
		return prefix + path
	default:
		return prefix + "/" + path
	}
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

// Handle accepts a standard library pattern. A leading method token such as
// "POST /hooks" is supported; a bare path registers the route for all methods.
func (r *Router) Handle(pattern string, handler http.Handler) *Route {
	method, path := splitPattern(pattern)

	return r.Method(method, path, WrapHandler(handler))
}

func (r *Router) HandleFunc(pattern string, handler http.HandlerFunc) *Route {
	method, path := splitPattern(pattern)

	return r.Method(method, path, WrapHandlerFunc(handler))
}

func splitPattern(pattern string) (string, string) {
	if before, after, ok := strings.Cut(pattern, " "); ok && before != "" && !strings.HasPrefix(before, "/") {
		return before, after
	}

	return "", pattern
}

// Handler validates and compiles every registered route into a single Handler.
// The route table is frozen after the first successful compilation.
func (r *Router) Handler() (Handler, error) {
	if r.table == nil {
		return nil, errNilRouter
	}

	r.table.mu.Lock()
	defer r.table.mu.Unlock()
	if r.table.sealed {
		if r.table.handler == nil {
			return nil, errNilRouter
		}

		return r.table.handler, nil
	}

	return r.table.compile()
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
