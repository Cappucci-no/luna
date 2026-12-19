package rest

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type (
	// A Router declares and compiles routes.
	Router struct {
		table *table
		scope scope
	}

	// A Route represents a single route in the router.
	Route struct {
		method     string
		host       string
		path       string
		name       string
		namePrefix string
		handler    Handler
		chain      Chain
		limits     Limits
		timeout    *time.Duration
		table      *table
	}

	table struct {
		routes  []*Route
		handler Handler
		mu      sync.Mutex
	}

	scope struct {
		prefix     string
		host       string
		namePrefix string
		chain      Chain
		limits     Limits
		timeout    *time.Duration
	}
)

// NewRouter returns a Router with an empty route table.
//
//	r := rest.NewRouter()
func NewRouter() *Router {
	return &Router{table: new(table)}
}

// Prefix returns a Router with the given path prefix appended.
//
//	r.Prefix("/api").Get("/health", ...)
//	// -> GET /api/health
func (r *Router) Prefix(prefix string) *Router {
	rr := *r
	rr.scope.prefix += strings.TrimRight(prefix, "/")

	return &rr
}

// Host returns a Router with the given host.
//
//	r.Host("example.com").Get("/health", ...)
//	// -> GET example.com/health
func (r *Router) Host(host string) *Router {
	rr := *r
	rr.scope.host = host

	return &rr
}

// Name returns a Router with the given name prefix appended.
//
//	r.Name("api.").Get("/health", ...).Name("health")
//	// -> route name: "api.health"
func (r *Router) Name(name string) *Router {
	rr := *r
	rr.scope.namePrefix += name

	return &rr
}

// Middleware returns a Router with the given middleware appended.
//
//	r.Middleware(auth).Get("/health", ...)
func (r *Router) Middleware(middleware ...Middleware) *Router {
	rr := *r
	rr.scope.chain = slices.Concat(r.scope.chain, middleware)

	return &rr
}

// Timeout returns a Router with the given timeout.
//
//	r.Timeout(5 * time.Second).Get("/health", ...)
func (r *Router) Timeout(timeout time.Duration) *Router {
	rr := *r
	rr.scope.timeout = &timeout

	return &rr
}

// Limits returns a Router with the given limits.
//
//	r.Limits(rest.Limits{Body: 1 << 20}).Post("/upload", ...)
func (r *Router) Limits(limits Limits) *Router {
	rr := *r
	rr.scope.limits = limits

	return &rr
}

// Group register routes within the current Router scope.
//
//	r.Group(func(r *rest.Router) {
//	    r.Get("/one", ...)
//	    r.Get("/two", ...)
//	})
func (r *Router) Group(f func(*Router)) {
	f(r)
}

// Get registers a route for the GET method.
//
//	r.Get("/health", ...)
func (r *Router) Get(path string, handler Handler) *Route {
	return r.Method(http.MethodGet, path, handler)
}

// Post registers a route for the POST method.
//
//	r.Post("/users", ...)
func (r *Router) Post(path string, handler Handler) *Route {
	return r.Method(http.MethodPost, path, handler)
}

// Put registers a route for the PUT method.
//
//	r.Put("/users/{id}", ...)
func (r *Router) Put(path string, handler Handler) *Route {
	return r.Method(http.MethodPut, path, handler)
}

// Patch registers a route for the PATCH method.
//
//	r.Patch("/users/{id}", ...)
func (r *Router) Patch(path string, handler Handler) *Route {
	return r.Method(http.MethodPatch, path, handler)
}

// Delete registers a route for the DELETE method.
//
//	r.Delete("/users/{id}", ...)
func (r *Router) Delete(path string, handler Handler) *Route {
	return r.Method(http.MethodDelete, path, handler)
}

// Head registers a route for the HEAD method.
//
//	r.Head("/health", ...)
func (r *Router) Head(path string, handler Handler) *Route {
	return r.Method(http.MethodHead, path, handler)
}

// Options registers a route for the OPTIONS method.
//
//	r.Options("/users", ...)
func (r *Router) Options(path string, handler Handler) *Route {
	return r.Method(http.MethodOptions, path, handler)
}

// Connect registers a route for the CONNECT method.
//
//	r.Connect("/tunnel", ...)
func (r *Router) Connect(path string, handler Handler) *Route {
	return r.Method(http.MethodConnect, path, handler)
}

// Trace registers a route for the TRACE method.
//
//	r.Trace("/debug", ...)
func (r *Router) Trace(path string, handler Handler) *Route {
	return r.Method(http.MethodTrace, path, handler)
}

// Any registers a route for any HTTP method.
//
//	r.Any("/hooks", ...)
func (r *Router) Any(path string, handler Handler) *Route {
	return r.Method("", path, handler)
}

// Method registers a route for the given HTTP method and path.
// An empty method registers the route for any method.
//
//	r.Method(http.MethodGet, "/health", ...)
func (r *Router) Method(method, path string, handler Handler) *Route {
	if r.table == nil {
		panic("rest: router must be created with rest.NewRouter")
	}

	r.table.mu.Lock()
	defer r.table.mu.Unlock()
	r.table.assertOpen()

	route := &Route{
		method:     strings.ToUpper(strings.TrimSpace(method)),
		host:       r.scope.host,
		path:       joinRoutePath(r.scope.prefix, path),
		namePrefix: r.scope.namePrefix,
		handler:    handler,
		chain:      slices.Clip(r.scope.chain),
		limits:     r.scope.limits,
		timeout:    r.scope.timeout,
		table:      r.table,
	}

	r.table.routes = append(r.table.routes, route)

	return route
}

// Handle registers an http.Handler with the given pattern.
//
//	r.Handle("GET /health", ...)
//	// -> handeler is an http.Handler example:
//	//     - any http.Handler implementation
func (r *Router) Handle(pattern string, handler http.Handler) *Route {
	method, path := splitPattern(pattern)

	return r.Method(method, path, WrapHandler(handler))
}

// HandleFunc registers an http.HandlerFunc with the given pattern.
//
//	r.HandleFunc("GET /health", ...)
//	// -> handeler is an http.HandlerFunc example:
//	//     - func(w http.ResponseWriter, r *http.Request) { ... }
func (r *Router) HandleFunc(pattern string, handler http.HandlerFunc) *Route {
	return r.Handle(pattern, handler)
}

// Handler validates and compiles the registered routes into a Handler.
// Successful compilation freezes registration and route changes.
// Routers can still derive scopes from the frozen table.
//
//	handler, err := r.Handler()
func (r *Router) Handler() (Handler, error) {
	if r.table == nil {
		return nil, errNilRouter
	}

	r.table.mu.Lock()
	defer r.table.mu.Unlock()
	if r.table.handler != nil {
		return r.table.handler, nil
	}

	return r.table.compile()
}

// Name sets the name of the Route with the enclosing name prefix.
//
//	r.Get("/health", ...).Name("health")
func (r *Route) Name(name string) *Route {
	r.mutate(func() {
		r.name = r.namePrefix + name
	})

	return r
}

// Middleware appends the given middleware to the Route.
//
//	r.Get("/users", ...).Middleware(Auth)
func (r *Route) Middleware(middleware ...Middleware) *Route {
	r.mutate(func() {
		r.chain.Append(middleware...)
	})

	return r
}

// Timeout sets the timeout of the Route.
//
//	r.Get("/users", ...).Timeout(5 * time.Second)
func (r *Route) Timeout(timeout time.Duration) *Route {
	r.mutate(func() {
		r.timeout = &timeout
	})

	return r
}

// Limits sets the limits of the Route.
//
//	r.Post("/users", ...).Limits(rest.Limits{Body: 1 << 20})
func (r *Route) Limits(limits Limits) *Route {
	r.mutate(func() {
		r.limits = limits
	})

	return r
}

// mutate locks the route table and applies fn to the Route.
func (r *Route) mutate(fn func()) {
	r.table.mu.Lock()
	defer r.table.mu.Unlock()

	r.table.assertOpen()
	fn()
}

// pattern returns the ServeMux pattern for this route.
func (r *Route) pattern() string {
	target := r.host + r.path
	if r.method == "" {
		return target
	}

	return r.method + " " + target
}

// assertOpen panics if the route table has been frozen by Router.Handler.
func (t *table) assertOpen() {
	if t.handler != nil {
		panic("rest: routes must be registered before Router.Handler freezes the table")
	}
}

func splitPattern(pattern string) (string, string) {
	if before, after, ok := strings.Cut(pattern, " "); ok && before != "" && !strings.HasPrefix(before, "/") {
		return before, after
	}

	return "", pattern
}

func joinRoutePath(prefix, path string) string {
	switch {
	case prefix == "" && path == "":
		return "/"
	case path == "":
		return prefix
	case strings.HasPrefix(path, "/"):
		return prefix + path
	default:
		return prefix + "/" + path
	}
}
