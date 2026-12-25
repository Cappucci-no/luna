package middleware

import "github.com/Cappucci-no/luna/rest"

// BodyLimit caps the number of request body bytes that downstream middleware
// and handlers may read. Reading beyond maxBytes produces a 413 error.
// It panics when maxBytes is not positive.
//
//	app := rest.New(rest.Options{Middleware: []rest.Middleware{
//		middleware.BodyLimit(10 << 20),
//	}})
func BodyLimit(maxBytes int64) rest.Middleware {
	if maxBytes <= 0 {
		panic("middleware: body limit must be positive")
	}

	return func(c *rest.Context, next rest.Handler) error {
		c.Req.LimitBody(maxBytes)
		return next(c)
	}
}
