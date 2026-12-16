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
	handler := serveStandard(t, mux)

	response := serve(handler, "GET", "/users/a%2Fb", "", "")
	if response.Code != 200 || response.Body.String() != "a/b" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestRouteRegistrationFreezesOnFirstServe(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/", func(c *rest.Context) error { return c.NoContent() })
	serve(serveStandard(t, mux), "GET", "/", "", "")

	defer func() {
		recovered := recover()
		message, ok := recovered.(string)
		if !ok || !strings.Contains(message, "routes must be registered") {
			t.Fatalf("late registration panic = %v", recovered)
		}
	}()

	mux.NewRouter().Get("/late", func(c *rest.Context) error { return c.NoContent() })
}
