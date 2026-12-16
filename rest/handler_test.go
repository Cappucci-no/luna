package rest_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestMiddlewareOrder(t *testing.T) {
	var calls []string
	mark := func(name string) rest.Middleware {
		return func(c *rest.Context, next rest.Handler) error {
			calls = append(calls, name+" before")
			err := next(c)
			calls = append(calls, name+" after")

			return err
		}
	}

	mux := newMux(rest.Options{Middleware: func(chain *rest.Chain) { chain.Append(mark("global")) }})
	api := mux.NewRouter().Prefix("/api").Middleware(mark("group"))
	api.Get("/users/{id}", func(c *rest.Context) error {
		calls = append(calls, "handler")

		return c.Text(c.Req.Param("id"))
	}).Middleware(mark("route"))
	handler := serveStandard(t, mux)

	response := serve(handler, "GET", "/api/users/1", "", "")
	if response.Code != 200 || response.Body.String() != "1" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}

	want := "global before,group before,route before,handler,route after,group after,global after"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls: %v", calls)
	}
}

// TestWrapHandlerFuncRunsThroughEngine proves a standard handler keeps its own
// status, header and body through the core Response adapter.
func TestWrapHandlerFuncRunsThroughEngine(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/std", rest.WrapHandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Standard", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("standard"))
	}))

	response := serve(serveStandard(t, mux), "GET", "/std", "", "")
	if response.Code != http.StatusCreated ||
		response.Body.String() != "standard" ||
		response.Header().Get("X-Standard") != "yes" {
		t.Fatalf("response: %d %q %v", response.Code, response.Body.String(), response.Header())
	}
}

// TestChainAppendAndPrependOrder pins how Chain places middleware: Append adds
// to the end, Prepend to the front, and Through runs outermost first.
func TestChainAppendAndPrependOrder(t *testing.T) {
	var order []string
	mark := func(name string) rest.Middleware {
		return func(c *rest.Context, next rest.Handler) error {
			order = append(order, name)
			return next(c)
		}
	}

	var chain rest.Chain
	chain.Append(mark("append"))
	chain.Prepend(mark("prepend"))

	handler := rest.Handler(func(c *rest.Context) error {
		order = append(order, "handler")
		return c.NoContent()
	}).Through(chain...)

	mux := newMux()
	mux.NewRouter().Get("/", handler)
	if response := pass(t, mux, httptest.NewRequest("GET", "/", nil)); response.Code != http.StatusNoContent {
		t.Fatalf("status = %d", response.Code)
	}

	want := []string{"prepend", "append", "handler"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}
