package routes

import "github.com/Cappucci-no/luna/rest"

func V1(r *rest.Router) {
	r.Get("/one", func(c *rest.Context) error {
		return c.Text("one")
	})
	// r.Get("/two", Tmp)
	//  .OpenAPI()
}

func Tmp(c *rest.Context) error {
	return c.Text("tmp")
}