package rest

import (
	"net/http"
)

type (
	// Handler declares a response and returns any unhandled error.
	Handler func(c *Context) error

	// Middleware wraps a handler through an explicit next call.
	Middleware func(c *Context, next Handler) error

	// Chain orders middleware from outermost to innermost.
	Chain []Middleware
)

// Append adds middleware to the end of the chain.
func (c *Chain) Append(mw ...Middleware) {
	*c = join(*c, mw)
}

// Prepend adds middleware to the front of the chain.
func (c *Chain) Prepend(mw ...Middleware) {
	*c = join(mw, *c)
}

// join returns a new chain holding a followed by b.
func join(a, b Chain) Chain {
	mws := make(Chain, 0, len(a)+len(b))
	mws = append(mws, a...)
	mws = append(mws, b...)

	return mws
}

// Through executes middleware in declaration order and unwinds in reverse.
func (h Handler) Through(middleware ...Middleware) Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		current, next := middleware[i], h
		h = func(c *Context) error {
			return current(c, next)
		}
	}

	return h
}

// WrapHandler schedules a standard handler after middleware returns.
func WrapHandler(handler http.Handler) Handler {
	return func(c *Context) error {
		return c.ServeHTTP(handler)
	}
}

// WrapHandlerFunc schedules a standard handler function.
func WrapHandlerFunc(handler http.HandlerFunc) Handler {
	return WrapHandler(handler)
}
