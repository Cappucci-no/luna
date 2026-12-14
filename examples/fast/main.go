// Command fast runs the same Luna application on the fasthttp engine. The engine
// lives in its own module (rest/engine/fast), so the core module carries no
// fasthttp dependency; the root module manages that module through require and
// replace directives.
package main

import (
	"log"
	"net/http"

	"github.com/Cappucci-no/luna"
	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine/fast"
)

func main() {
	app := luna.New(luna.Options{
		REST: rest.Options{Factory: fast.New},
	})

	app.Get("/health", func(c *rest.Context) error { return c.Text("ok") })

	app.Get("/users/{id}", func(c *rest.Context) error {
		return c.JSON(map[string]string{"id": c.Req.Param("id")})
	})

	app.Get("/missing-file", func(c *rest.Context) error {
		return c.Status(http.StatusNotFound).JSON(map[string]string{"message": "not found"})
	})

	log.Fatal(app.Run())
}
