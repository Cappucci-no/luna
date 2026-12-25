package routes

import "github.com/Cappucci-no/luna/rest"

// V1 registers versioned routes on r.
//
//	r.Prefix("/v1").Group(V1)
func V1(r *rest.Router) {
	r.Get("/one", func(c *rest.Context) error {
		return c.Text("one")
	})
}

// Tmp writes a temporary response.
//
//	err := routes.Tmp(c)
func Tmp(c *rest.Context) error {
	return c.Text("tmp")
}
