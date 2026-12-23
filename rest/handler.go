package rest

import (
	"net/http"
	"slices"
)

type (
	// Handler returns a business error or a terminal response directly.
	// A raw response is non-nil even on success. Use h.Through() when invoking
	// a handler outside the router and checking its returned error.
	//
	//	return c.JSON(user).Status(http.StatusCreated)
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
	h = h.handle
	for i := len(middleware) - 1; i >= 0; i-- {
		next, curr := h, middleware[i]
		h = func(c *Context) error {
			return c.kernel.boundary(c, "middleware panic", func() error {
				return unwrapReply(curr(c, next))
			})
		}
	}

	return h
}

// handle resolves a terminal response and normalizes errors before control
// returns to the caller.
func (h Handler) handle(c *Context) error {
	return c.kernel.boundary(c, "handler panic", func() error {
		return unwrapReply(h(c))
	})
}

// unwrapReply extracts the error from a directly returned reply.
// Wrapped errors and other handler errors pass through unchanged.
func unwrapReply(err error) error {
	if r, ok := err.(*reply); ok {
		return r.err
	}
	return err
}

// WrapHandler converts an http.Handler into a Handler.
// It returns ErrResponseCommitted if the response is already committed.
//
//	handler := rest.WrapHandler(http.FileServer(files))
func WrapHandler(handler http.Handler) Handler {
	return func(c *Context) error {
		if c.response.Committed() {
			return ErrResponseCommitted
		}

		handler.ServeHTTP(c, c.Req.raw)

		if !c.response.Committed() {
			c.response.WriteHeader(http.StatusOK)
		}

		return nil
	}
}
