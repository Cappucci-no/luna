package rest_test

import (
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

// businessServices stands in for an application's own dependency container. The
// framework stores the value without inspecting it.
type businessServices struct{ Name string }

// newBusinessMux builds a Mux served by the capability-free stub engine, so a
// single request can be dispatched straight through the endpoint.
func newBusinessMux(t *testing.T, handler rest.Handler) (*stubEngine, *rest.Mux) {
	t.Helper()

	stub := &stubEngine{}
	mux := rest.New(rest.Options{
		Config: func(c *rest.Config) { c.MaxBodyBytes = 0 },
		Engine: func() (engine.Engine, error) { return stub, nil },
	})
	mux.Get("/", handler)

	if _, err := mux.Engine(); err != nil {
		t.Fatal(err)
	}

	return stub, mux
}

func TestSetBusinessReachesHandler(t *testing.T) {
	var observed any
	stub, mux := newBusinessMux(t, func(c *rest.Context) error {
		observed = c.Business()

		return c.Text("ok")
	})
	mux.SetBusiness(&businessServices{Name: "luna"})

	writer := &bareWriter{header: make(http.Header)}
	stub.endpoint(writer, bareReader{})

	services, ok := observed.(*businessServices)
	if !ok || services.Name != "luna" {
		t.Fatalf("business: %#v", observed)
	}
	if writer.status != http.StatusOK || writer.body.String() != "ok" {
		t.Fatalf("response: %d %q", writer.status, writer.body.String())
	}
}

func TestBusinessDefaultsToNil(t *testing.T) {
	var observed any
	stub, _ := newBusinessMux(t, func(c *rest.Context) error {
		observed = c.Business()

		return c.NoContent()
	})

	writer := &bareWriter{header: make(http.Header)}
	stub.endpoint(writer, bareReader{})

	if observed != nil {
		t.Fatalf("absent business: %#v", observed)
	}
}
