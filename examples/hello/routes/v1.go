package routes

import "github.com/Cappucci-no/luna/rest"

// V1 registers the v1 route group. Paths are relative to the scope prefix the
// caller installed, so "/one" resolves to "/v1/one".
func V1(r *rest.Router) {
	r.Get("/one", func(c *rest.Context) error {
		return c.Text("one")
	})
	r.Get("/two", func(c *rest.Context) error {
		return c.Text("two")
	})
}
