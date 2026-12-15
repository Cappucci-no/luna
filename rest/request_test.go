package rest_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

// TestRequestSetContextReplacesContext checks the seam middleware uses to attach
// request-scoped values, and that ignoring a nil context keeps the engine's.
func TestRequestSetContextReplacesContext(t *testing.T) {
	quietLogs(t)

	mux := newMux()

	type key struct{}

	values := make(map[string]string)
	var engineContext context.Context

	mux.Get("/", func(c *rest.Context) error {
		engineContext = c.Req.Context()
		if value, ok := engineContext.Value(key{}).(string); ok {
			values["derived"] = value
		}
		c.Req.SetContext(nil)
		if c.Req.Context() != engineContext {
			values["nil"] = "changed"
		}

		return c.NoContent()
	})

	mux.Get("/attached", func(c *rest.Context) error {
		c.Req.SetContext(context.WithValue(c.Req.Context(), key{}, "attached"))
		values["attached"], _ = c.Req.Context().Value(key{}).(string)

		return c.NoContent()
	})

	engine := serveStandard(t, mux)

	if response := serve(engine, http.MethodGet, "/", "", ""); response.Code != http.StatusNoContent {
		t.Fatalf("status: %d", response.Code)
	}
	if response := serve(engine, http.MethodGet, "/attached", "", ""); response.Code != http.StatusNoContent {
		t.Fatalf("status: %d", response.Code)
	}

	if values["nil"] != "" {
		t.Error("SetContext(nil) replaced the engine context")
	}
	if values["attached"] != "attached" {
		t.Errorf("attached value: %q", values["attached"])
	}
}
