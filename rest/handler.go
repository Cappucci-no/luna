package rest

import (
	"net/http"
	"slices"
)

// Handler declares a reply and returns any unhandled error.
type Handler func(c *Context) error

// Middleware wraps a handler through an explicit next call.
type Middleware func(c *Context, next Handler) error

// Chain orders middleware from outermost to innermost.
type Chain []Middleware

// Append adds middleware to the end of the chain.
func (c *Chain) Append(middleware ...Middleware) {
	*c = append(*c, middleware...)
}

// Prepend adds middleware to the front of the chain.
func (c *Chain) Prepend(middleware ...Middleware) {
	*c = slices.Concat(middleware, *c)
}

// Through composes middleware around h in declaration order, outermost first.
// With no middleware it returns h unchanged.
func (h Handler) Through(middleware ...Middleware) Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		next, current := h, middleware[i]
		h = func(c *Context) error {
			return current(c, next)
		}
	}

	return h
}

// HandlerRunner is an optional capability: an Engine runs a standard http.Handler
// on its own native request and writer, then reports the resulting status and
// size back to Response so commitment tracking stays intact.
type HandlerRunner interface {
	ServeHTTP(c *Context, handler http.Handler) error
}

// WrapHandler adapts a standard http.Handler into a Handler. The serving Engine
// must implement HandlerRunner.
func WrapHandler(handler http.Handler) Handler {
	return func(c *Context) error {
		runner, ok := c.Response.writer.(HandlerRunner)
		if !ok {
			return unsupported("http.Handler execution")
		}

		return runner.ServeHTTP(c, handler)
	}
}

// WrapHandlerFunc adapts a standard handler function.
func WrapHandlerFunc(handler http.HandlerFunc) Handler {
	return WrapHandler(handler)
}
