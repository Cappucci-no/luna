// Package engine holds the HTTP contracts the REST core depends on and every
// engine implementation provides: the Engine itself, the Endpoint it dispatches,
// and the request and response views it adapts. Nothing here imports the REST
// core, so an engine implementation depends on this package and the core, never
// the other way around.
package engine

import (
	"context"
	"errors"
	"net"
)

// ErrAbort is the response abort signal. Engine boundaries turn it into a
// connection abort in their native protocol rather than writing another reply.
var ErrAbort = errors.New("engine: abort response")

// Endpoint is what the REST core hands an Engine: a fully composed handler that
// reads through r and writes through w. The Engine owns routing, captures path
// parameters, and calls this once per matched request.
type Endpoint func(w ResponseWriter, r RequestReader)

// Factory builds the Engine that serves a route set. It runs once, on the first
// Engine call of the Mux, so construction and route registration failures are
// reported before anything serves. An application picks its engine by choosing
// the constructor that carries the factory, never by editing request policy.
type Factory func() (Engine, error)

// Engine runs the HTTP protocol and routes requests. It registers patterns at
// build time and dispatches at serve time on its own shortest path. Each Engine
// owns its routing and parameter storage; the REST core never sees either.
type Engine interface {
	// Handle registers ep for pattern. It runs once per route before serving and
	// panics on an invalid or conflicting pattern, matching http.ServeMux.Handle.
	Handle(pattern Pattern, ep Endpoint)
	// Serve listens on listener and dispatches until the server closes.
	Serve(listener net.Listener) error
	// Shutdown drains active requests.
	Shutdown(ctx context.Context) error
	// Close stops immediately, closing listeners and active connections.
	Close() error
}

// Pattern identifies one route registration: an optional method, an optional
// host, and a path. An empty Method matches every method; an empty Host matches
// every host. Path uses http.ServeMux syntax, such as /users/{id}.
type Pattern struct {
	Method string
	Host   string
	Path   string
}
