package middleware

import "github.com/Cappucci-no/luna/rest"

// Errors applies configure to an error policy and returns its middleware.
//
//	app := rest.New(rest.Options{Middleware: []rest.Middleware{
//		middleware.Errors(func(e *rest.Errors) {
//			e.Map(ErrNotFound, http.StatusNotFound)
//		}),
//	}})
func Errors(configure func(*rest.Errors)) rest.Middleware {
	var policy rest.Errors
	configure(&policy)

	return policy.Middleware()
}
