package rest_test

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/Cappucci-no/luna/rest"
)

func TestContextRouteReportsPattern(t *testing.T) {
	mux := newMux()
	mux.Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Route()) })

	response := serve(serveStandard(t, mux), "GET", "/users/7", "", "")
	if body := response.Body.String(); body != "/users/{id}" {
		t.Fatalf("route = %q, want the pattern", body)
	}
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

// TestContextFilesReadsConfiguredFS proves Options.Files is what handlers reach
// through Context.Files.
func TestContextFilesReadsConfiguredFS(t *testing.T) {
	mux := newMux(rest.Options{
		Files: fstest.MapFS{"greeting.txt": &fstest.MapFile{Data: []byte("hello from fs")}},
	})
	mux.NewRouter().Get("/", func(c *rest.Context) error {
		files := c.Files()
		if files == nil {
			return errors.New("configured filesystem is missing")
		}

		data, err := fs.ReadFile(files, "greeting.txt")
		if err != nil {
			return err
		}

		return c.Text(string(data))
	})

	response := pass(t, mux, httptest.NewRequest("GET", "/", nil))
	if response.Code != http.StatusOK || response.Body.String() != "hello from fs" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

// TestContextFilesIsNilWithoutConfiguration keeps the OS-path case honest: a
// handler can tell that no filesystem was supplied.
func TestContextFilesIsNilWithoutConfiguration(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/", func(c *rest.Context) error {
		if c.Files() != nil {
			return errors.New("unexpected filesystem")
		}

		return c.NoContent()
	})

	if response := pass(t, mux, httptest.NewRequest("GET", "/", nil)); response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}
