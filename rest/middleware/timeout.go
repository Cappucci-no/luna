package middleware

import (
	"time"

	"github.com/Cappucci-no/luna/rest"
)

// Timeout bounds the request context for the remaining handler and deferred
// response production.
// A non-positive duration leaves the deadline unchanged.
// Context deadlines are cooperative and can only tighten an enclosing deadline.
//
//	app := rest.New(rest.Options{Middleware: []rest.Middleware{
//		middleware.Timeout(5 * time.Second),
//	}})
func Timeout(timeout time.Duration) rest.Middleware {
	return func(c *rest.Context, next rest.Handler) error {
		c.Timeout(timeout)

		err := next(c)
		if err != nil {
			return err
		}
		if err := c.Req.Context().Err(); err != nil {
			return err
		}

		return nil
	}
}
