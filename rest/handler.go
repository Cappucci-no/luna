package rest

import (
	"net/http"
	"slices"
)

type (
	// Handler defines the method for handling HTTP requests.
	Handler func(c *Context) error

	// Middleware defines the method for wrapping a Handler.
	Middleware func(c *Context, next Handler) error

	// A Chain is an ordered collection of middleware.
	Chain []Middleware
)

// Append appends middleware to the end of the chain.
func (c *Chain) Append(middleware ...Middleware) {
	*c = append(*c, middleware...)
}

// Prepend prepends middleware to the beginning of the chain.
func (c *Chain) Prepend(middleware ...Middleware) {
	*c = slices.Concat(middleware, *c)
}

// Through returns a Handler wrapped with the given middleware.
// Middleware executes in the order provided.
//
//	handler.Through(mw1, mw2)
func (h Handler) Through(middleware ...Middleware) Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		next, curr := h, middleware[i]
		h = func(c *Context) error {
			return curr(c, next)
		}
	}

	return h
}

// WrapHandler converts an http.Handler into a Handler.
// It returns ErrResponseCommitted if the response is already committed.
//
//	handler := rest.WrapHandler(http.FileServer(files))
func WrapHandler(handler http.Handler) Handler {
	return func(c *Context) error {
		if c.Committed() {
			return ErrResponseCommitted
		}

		handler.ServeHTTP(c.Response.HTTPWriter(), c.Req.raw)

		if !c.Committed() {
			c.Response.WriteHeader(http.StatusOK)
		}

		return nil
	}
}
