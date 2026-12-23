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

func TestContextFilesReadsConfiguredFS(t *testing.T) {
	mux := newMux(rest.Options{
		Files: fstest.MapFS{"greeting.txt": &fstest.MapFile{Data: []byte("hello from fs")}},
	})
	mux.Router.Get("/", func(c *rest.Context) error {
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

func TestContextFilesIsNilWithoutConfiguration(t *testing.T) {
	mux := newMux()
	mux.Router.Get("/", func(c *rest.Context) error {
		if c.Files() != nil {
			return errors.New("unexpected filesystem")
		}

		return c.NoContent()
	})

	if response := pass(t, mux, httptest.NewRequest("GET", "/", nil)); response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNoContent)
	}
}

func TestContextSeparatesRequestAndResponse(t *testing.T) {
	k := &rest.Kernel{Handler: func(c *rest.Context) error {
		if _, ok := any(c).(http.ResponseWriter); ok {
			t.Fatal("Context exposes the response writer directly")
		}
		var w http.ResponseWriter = &c.Resp
		w.Header().Set("X-Source", "response")
		return c.Text(c.Req.Header("X-Source")).Status(http.StatusCreated)
	}}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Source", "request")
	w := httptest.NewRecorder()
	k.ServeHTTP(w, req)
	if w.Code != http.StatusCreated || w.Result().Header.Get("X-Source") != "response" || w.Body.String() != "request" {
		t.Fatalf("status=%d headers=%v body=%q", w.Code, w.Result().Header, w.Body.String())
	}
}

func TestContextValues(t *testing.T) {
	const userKey = "auth.user"
	mux := newMux(rest.Options{Middleware: func(chain *rest.Chain) {
		chain.Append(func(c *rest.Context, next rest.Handler) error {
			if c.Get(userKey) != nil || c.Get("name") != nil {
				t.Fatal("values carried over from another request")
			}
			c.Set(userKey, 42)
			c.Set("name", "before")
			err := next(c)
			if c.Get("name") != "after" {
				t.Fatal("middleware did not see handler update")
			}
			return err
		})
	}})
	mux.Get("/", func(c *rest.Context) error {
		if id, ok := c.Get(userKey).(int); !ok || id != 42 {
			t.Fatal("missing user ID")
		}
		if c.Req.Context().Value(userKey) != nil {
			t.Fatal("local value leaked into request context")
		}
		if _, ok := c.Get("name").(int); ok {
			t.Fatal("unexpected type assertion")
		}
		name := c.Get("name").(string)
		c.Set("name", "after")
		return c.Text(name)
	})
	for range 4 {
		resp := pass(t, mux, httptest.NewRequest("GET", "/", nil))
		if resp.Code != http.StatusOK || resp.Body.String() != "before" {
			t.Fatalf("response: %d %q", resp.Code, resp.Body.String())
		}
	}
}

func BenchmarkContextValues(b *testing.B) {
	for _, tc := range []struct {
		name   string
		handle rest.Handler
	}{
		{"Baseline", func(c *rest.Context) error { return c.Text("Luna") }},
		{"SetGet", func(c *rest.Context) error {
			c.Set("name", "Luna")
			return c.Text(c.Get("name").(string))
		}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			mux := rest.New(rest.Options{Routes: func(r *rest.Router) {
				r.Get("/", tc.handle)
			}})
			req := benchmarkRequest(http.MethodGet, "/")
			w := httptest.NewRecorder()
			b.ReportAllocs()
			for b.Loop() {
				w.Body.Reset()
				mux.ServeHTTP(w, req)
			}
		})
	}
}
