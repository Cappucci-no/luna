package rest

import (
	"fmt"
	"net/http"
	"slices"
	"sync"
)

var contexts = sync.Pool{New: func() any { return new(Context) }}

type (
	// Options supplies trusted proxies and global middleware to a REST engine.
	Options struct {
		Proxies    []string
		Middleware []Middleware
	}

	// An Engine combines a router, global middleware, and HTTP execution behind
	// one http.Handler. Routes may be added through the promoted Router methods
	// until compilation freezes the table on the first request.
	Engine struct {
		*Router

		proxies proxies
		global  []Middleware
		handler Handler
		once    sync.Once
		err     error
	}
)

// New returns a REST engine configured with opts. Global middleware runs in slice
// order, with the first entry outermost. It panics if given more than one
// Options, a nil middleware, or an invalid trusted proxy.
//
//	app := rest.New()
//	app := rest.New(rest.Options{Middleware: []rest.Middleware{middleware.RequestID()}})
func New(options ...Options) *Engine {
	if len(options) > 1 {
		panic("rest: New accepts at most one Options")
	}

	var opts Options
	if len(options) == 1 {
		opts = options[0]
	}

	proxies, err := parseProxies(opts.Proxies...)
	if err != nil {
		panic(err)
	}
	if err := validateChain(opts.Middleware); err != nil {
		panic(fmt.Errorf("rest: global middleware invalid: %w", err))
	}

	return &Engine{
		Router:  NewRouter(),
		proxies: proxies,
		global:  slices.Clone(opts.Middleware),
	}
}

// ServeHTTP prepares the engine on first use, executes the matched handler, and
// commits the response. A compilation failure answers 503 without entering
// the application pipeline.
func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := e.prepare(); err != nil {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}

	c := e.acquire(r, w)
	defer c.release()

	serve(c, e.handler)
}

// prepare compiles the routes once, wraps them with global middleware, and
// caches the resulting error.
func (e *Engine) prepare() error {
	e.once.Do(func() {
		handler, err := e.Router.Handler()
		if err != nil {
			e.err = err
			return
		}

		e.handler = handler.compose(e.global)
	})

	return e.err
}

// serve runs the handler, writes the response, and falls back on unhandled failures.
func serve(c *Context, handler Handler) {
	err := unwrapReply(handler(c))
	if err != nil {
		if c.Resp.Committed() {
			panic(http.ErrAbortHandler)
		}
		if handleUnhandledError(c, err) != nil {
			c.Resp.setFallback()
		}
	} else if c.Resp.Committed() {
		return
	}

	if err := c.Resp.write(); err != nil {
		if c.Resp.Committed() {
			panic(http.ErrAbortHandler)
		}
		c.Resp.setFallback()
		if err := c.Resp.write(); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

// acquire takes a pooled Context and binds it to the incoming request.
func (e *Engine) acquire(r *http.Request, w http.ResponseWriter) *Context {
	c := contexts.Get().(*Context)
	c.Req = Request{
		raw:     r,
		writer:  w,
		proxies: e.proxies,
	}

	header := w.Header()
	clear(header)
	c.Resp = Response{
		ctx:    c,
		writer: w,
		header: header,
		head:   r.Method == http.MethodHead,
	}

	return c
}

// release cancels derived contexts, releases request resources, and returns c to the pool.
func (c *Context) release() {
	for i := len(c.cancels) - 1; i >= 0; i-- {
		c.cancels[i]()
	}
	clear(c.cancels)

	if raw := c.Req.raw; raw != nil && raw.MultipartForm != nil {
		_ = raw.MultipartForm.RemoveAll()
		raw.MultipartForm = nil
	}

	clear(c.values)
	clear(c.probe.header)
	*c = Context{
		values:  c.values,
		cancels: c.cancels[:0],
		probe:   probe{header: c.probe.header},
	}
	contexts.Put(c)
}
