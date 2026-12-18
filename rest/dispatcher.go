package rest

import (
	"errors"
	"fmt"
	"net/http"
)

var errNilRouter = errors.New("rest: router is uninitialized")

type dispatcher struct {
	mux *http.ServeMux
}

type match struct {
	route   *Route
	handler Handler
}

func (m *match) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.(*probe).matched = m
}

type probe struct {
	header  http.Header
	matched *match
	status  int
}

func (p *probe) Header() http.Header {
	if p.header == nil {
		p.header = make(http.Header)
	}

	return p.header
}

func (p *probe) WriteHeader(status int) {
	if p.status == 0 {
		p.status = status
	}
}

func (p *probe) Write(body []byte) (int, error) {
	if p.status == 0 {
		p.status = http.StatusOK
	}

	return len(body), nil
}

// compile validates the declarations, builds the route pipelines, registers
// them with a private ServeMux, and returns the dispatcher entry point.
func (t *table) compile() (Handler, error) {
	var problems []error
	names := make(map[string]*Route, len(t.routes))
	for _, route := range t.routes {
		if route.name == "" {
			continue
		}
		if previous, exists := names[route.name]; exists {
			problems = append(problems, fmt.Errorf(
				"duplicate route name %q on %s and %s",
				route.name, previous.pattern.String(), route.pattern.String(),
			))
			continue
		}
		names[route.name] = route
	}

	d := &dispatcher{mux: http.NewServeMux()}
	for _, route := range t.routes {
		if route.handler == nil {
			problems = append(problems, fmt.Errorf("route %s has no handler", route.pattern.String()))
			continue
		}
		if route.timeout != nil && *route.timeout < 0 {
			problems = append(problems, fmt.Errorf("route %s has a negative timeout", route.pattern.String()))
			continue
		}
		if err := validateChain(route.chain); err != nil {
			problems = append(problems, fmt.Errorf("route %s middleware: %w", route.pattern.String(), err))
			continue
		}

		handler := route.handler.Through(route.chain...)
		entry := &match{route: route, handler: handler}
		if err := registerRoute(d.mux, route.pattern.String(), entry); err != nil {
			problems = append(problems, err)
		}
	}

	if len(problems) > 0 {
		return nil, fmt.Errorf("rest: route compilation failed: %w", errors.Join(problems...))
	}

	t.names = names
	t.handler = d.dispatch
	t.sealed = true

	return t.handler, nil
}

func validateChain(chain Chain) error {
	for i, middleware := range chain {
		if middleware == nil {
			return fmt.Errorf("middleware %d is nil", i)
		}
	}

	return nil
}

func registerRoute(mux *http.ServeMux, pattern string, handler http.Handler) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("route %q: %v", pattern, recovered)
		}
	}()

	mux.Handle(pattern, handler)

	return nil
}

func (d *dispatcher) dispatch(c *Context) error {
	p := &c.probe
	// A middleware may dispatch again on the same context.
	if p.status != 0 {
		clear(p.header)
		p.status = 0
	}
	p.matched = nil
	d.mux.ServeHTTP(p, c.Req.raw)

	config := c.kernel.config()
	if matched := p.matched; matched != nil {
		timeout := config.Timeout
		if matched.route.timeout != nil {
			timeout = *matched.route.timeout
		}
		c.applyPolicy(config.Limits.merge(matched.route.limits), timeout)

		return matched.handler(c)
	}

	// Misses have no route handler, but global middleware still runs around
	// dispatch and may inspect the request after next returns. Apply the base
	// limits and make the body available only now.
	c.applyPolicy(config.Limits, config.Timeout)

	status := p.status
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if location := p.header.Get("Location"); location != "" {
			c.Header("Location", location)
			c.Status(status)
			return nil
		}
	case http.StatusNotFound:
		return errNotFound
	case http.StatusMethodNotAllowed:
		if allow := p.header.Get("Allow"); allow != "" {
			c.Response.writer.Header().Set("Allow", allow)
		}

		return errMethodNotAllowed
	}

	if status >= http.StatusBadRequest && status <= 599 {
		return &httpError{code: status}
	}

	return errNotFound
}
