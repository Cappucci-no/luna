package rest_test

import (
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestParams(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/users/{id}", func(c *rest.Context) error {
		return c.Text(c.Req.Param("id"))
	})
	engine := serveStandard(t, mux)

	response := serve(engine, "GET", "/users/a%2Fb", "", "")
	if response.Code != 200 || response.Body.String() != "a/b" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestRouteRegistrationFreezesOnEngineBuild(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/", func(c *rest.Context) error { return c.NoContent() })
	serveStandard(t, mux)

	defer func() {
		recovered := recover()
		message, ok := recovered.(string)
		if !ok || !strings.Contains(message, "routes must be registered") {
			t.Fatalf("late registration panic = %v", recovered)
		}
	}()

	mux.NewRouter().Get("/late", func(c *rest.Context) error { return c.NoContent() })
}
