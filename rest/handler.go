package rest

import (
	"fmt"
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

// WrapHandler converts an http.Handler into a Handler.
// It returns ErrResponseCommitted if the response is already committed and
// writes 200 when the wrapped handler commits nothing.
//
//	handler := rest.WrapHandler(http.FileServer(files))
func WrapHandler(handler http.Handler) Handler {
	return func(c *Context) error {
		if c.Resp.Committed() {
			return ErrResponseCommitted
		}

		handler.ServeHTTP(c, c.Req.raw)

		if !c.Resp.Committed() {
			c.Resp.WriteHeader(http.StatusOK)
		}

		return nil
	}
}

// Append appends middleware to the end of the chain.
//
//	chain.Append(auth, tracing)
func (c *Chain) Append(middleware ...Middleware) {
	*c = append(*c, middleware...)
}

// Prepend prepends middleware to the beginning of the chain.
//
//	chain.Prepend(auth, tracing)
func (c *Chain) Prepend(middleware ...Middleware) {
	*c = slices.Concat(middleware, *c)
}

// Through returns a Handler wrapped with the given middleware.
// Middleware executes in the order provided.
//
//	handler.Through(mw1, mw2)
func (h Handler) Through(middleware ...Middleware) Handler {
	return h.compose(middleware)
}

// compose wraps h with every middleware in execution order.
func (h Handler) compose(middleware Chain) Handler {
	h = h.handle
	for i := len(middleware) - 1; i >= 0; i-- {
		h = h.layer(middleware[i])
	}

	return h
}

// layer wraps next with middleware and unwraps its reply.
func (h Handler) layer(middleware Middleware) Handler {
	return func(c *Context) error {
		return unwrapReply(middleware(c, h))
	}
}

// validateChain reports the index of the first nil middleware.
func validateChain(chain Chain) error {
	for i, middleware := range chain {
		if middleware == nil {
			return fmt.Errorf("middleware %d is nil", i)
		}
	}

	return nil
}

// handle unwraps the reply returned by h.
func (h Handler) handle(c *Context) error {
	return unwrapReply(h(c))
}

// unwrapReply extracts the error from a directly returned reply.
// Wrapped errors and other handler errors pass through unchanged.
func unwrapReply(err error) error {
	if r, ok := err.(*reply); ok {
		return r.err
	}

	return err
}
