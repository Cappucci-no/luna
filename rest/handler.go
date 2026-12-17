package rest

import (
	"net/http"
	"slices"
)

type Handler func(c *Context) error

type Middleware func(c *Context, next Handler) error

type Chain []Middleware

func (c *Chain) Append(middleware ...Middleware) {
	*c = append(*c, middleware...)
}

func (c *Chain) Prepend(middleware ...Middleware) {
	*c = slices.Concat(middleware, *c)
}

func (h Handler) Through(middleware ...Middleware) Handler {
	for i := len(middleware) - 1; i >= 0; i-- {
		next, curr := h, middleware[i]
		h = func(c *Context) error {
			return curr(c, next)
		}
	}

	return h
}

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

func WrapHandlerFunc(handler http.HandlerFunc) Handler {
	return WrapHandler(handler)
}
