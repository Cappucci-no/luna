package rest

import (
	"errors"
	"fmt"
	"net/http"
)

var errNilRouter = errors.New("rest: router is uninitialized")

type (
	dispatcher struct {
		mux *http.ServeMux
	}

	match struct {
		route   *Route
		handler Handler
	}

	probe struct {
		header  http.Header
		matched *match
		status  int
	}
)

// ServeHTTP records the matched route on the router probe.
func (m *match) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.(*probe).matched = m
}

// Header returns the probe's header map, allocating it on first use.
func (p *probe) Header() http.Header {
	if p.header == nil {
		p.header = make(http.Header)
	}

	return p.header
}

// WriteHeader records the first status emitted by ServeMux.
func (p *probe) WriteHeader(status int) {
	if p.status == 0 {
		p.status = status
	}
}

// Write records the implicit status produced by a matching ServeMux handler.
func (p *probe) Write(body []byte) (int, error) {
	if p.status == 0 {
		p.status = http.StatusOK
	}

	return len(body), nil
}

// compile validates the routes and builds the dispatcher Handler.
// On success it consumes the route table and freezes registration.
func (t *table) compile() (Handler, error) {
	var problems []error
	names := make(map[string]*Route)
	for _, route := range t.routes {
		if route.name == "" {
			continue
		}
		if previous, exists := names[route.name]; exists {
			problems = append(problems, fmt.Errorf(
				"duplicate route name %q on %s and %s",
				route.name, previous.pattern(), route.pattern(),
			))
			continue
		}
		names[route.name] = route
	}

	d := &dispatcher{mux: http.NewServeMux()}
	for _, route := range t.routes {
		if route.handler == nil {
			problems = append(problems, fmt.Errorf("route %s has no handler", route.pattern()))
			continue
		}
		if err := validateChain(route.chain); err != nil {
			problems = append(problems, fmt.Errorf("route %s middleware: %w", route.pattern(), err))
			continue
		}

		handler := route.handler
		if len(route.chain) > 0 {
			handler = handler.compose(route.chain)
		}
		entry := &match{route: route, handler: handler}
		if err := registerRoute(d.mux, route.pattern(), entry); err != nil {
			problems = append(problems, err)
		}
	}

	if len(problems) > 0 {
		return nil, fmt.Errorf("rest: route compilation failed: %w", errors.Join(problems...))
	}

	t.routes = nil
	t.handler = d.dispatch

	return t.handler, nil
}

// dispatch resolves a request to a route, redirect, or classified HTTP error.
func (d *dispatcher) dispatch(c *Context) error {
	p := &c.probe
	// A middleware may dispatch again on the same context.
	if p.status != 0 {
		clear(p.header)
		p.status = 0
	}
	p.matched = nil
	d.mux.ServeHTTP(p, c.Req.raw)

	if matched := p.matched; matched != nil {
		return matched.handler(c)
	}

	status := p.status
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if location := p.header.Get("Location"); location != "" {
			return c.Redirect(location).Status(status)
		}
	case http.StatusNotFound:
		return errNotFound
	case http.StatusMethodNotAllowed:
		if allow := p.header.Get("Allow"); allow != "" {
			c.Resp.stageAllow(allow)
		}

		return errMethodNotAllowed
	}

	if status >= http.StatusBadRequest && status <= 599 {
		return Error{Status: status}
	}

	return errNotFound
}

// registerRoute registers pattern on mux and returns ServeMux conflicts as errors.
func registerRoute(mux *http.ServeMux, pattern string, handler http.Handler) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("route %q: %v", pattern, recovered)
		}
	}()

	mux.Handle(pattern, handler)

	return nil
}
