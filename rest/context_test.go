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

// businessServices stands in for an application's own dependency container. The
// framework stores the value without inspecting it.
type businessServices struct{ Name string }

func TestSetBusinessReachesHandler(t *testing.T) {
	mux := newMux()
	mux.SetBusiness(&businessServices{Name: "luna"})
	mux.Get("/", func(c *rest.Context) error {
		services, ok := c.Business().(*businessServices)
		if !ok {
			return errors.New("business value missing")
		}

		return c.Text(services.Name)
	})

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusOK || response.Body.String() != "luna" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestBusinessDefaultsToNil(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		if c.Business() != nil {
			return errors.New("unexpected business value")
		}

		return c.NoContent()
	})

	if response := serve(serveStandard(t, mux), "GET", "/", "", ""); response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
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
