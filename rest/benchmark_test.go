package rest_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

// benchWriter discards output without accumulating a growing recorder body.
type benchWriter struct {
	header http.Header
	status int
}

func (w *benchWriter) Header() http.Header               { return w.header }
func (w *benchWriter) WriteHeader(code int)              { w.status = code }
func (w *benchWriter) Write(p []byte) (int, error)       { return len(p), nil }
func (w *benchWriter) WriteString(s string) (int, error) { return len(s), nil }

func BenchmarkCore(b *testing.B) {
	benchmarkCore(b, false)
}

func BenchmarkCoreWithID(b *testing.B) {
	benchmarkCore(b, true)
}

func benchmarkCore(b *testing.B, requestID bool) {
	type input struct {
		Name   string `json:"name" query:"name"`
		Page   int    `json:"page" query:"page"`
		Active bool   `json:"active" query:"active"`
	}
	next := func(c *rest.Context, h rest.Handler) error { return h(c) }
	empty := func(c *rest.Context) error { return c.NoContent() }

	kernel := rest.New(rest.Options{
		Config: func(c *rest.Config) { c.RequestID = requestID },
		Routes: func(r *rest.Router) {
			r.Get("/static", empty)
			r.Get("/param/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })
			r.Get("/json", func(c *rest.Context) error { return c.JSON(input{Name: "Ada"}) })
			r.Get("/middleware", empty).Middleware(next, next, next, next, next)
			r.Get("/query", func(c *rest.Context) error {
				_, err := c.Req.BindQuery[input]()
				return err
			})
			r.Post("/bind", func(c *rest.Context) error {
				_, err := c.Req.Bind[input]()
				return err
			})
			r.Get("/stream", func(c *rest.Context) error { return c.Stream(strings.NewReader("abc"), "text/plain") })
		},
	})

	for _, tc := range []struct {
		name, method, path string
		code               int
	}{
		{"static", "GET", "/static", 204},
		{"param", "GET", "/param/42", 200},
		{"json", "GET", "/json", 200},
		{"middleware5", "GET", "/middleware", 204},
		{"query", "GET", "/query?name=Ada&page=42&active=true", 200},
		{"bind", "POST", "/bind", 200},
		{"stream", "GET", "/stream", 200},
		{"miss", "GET", "/missing", 404},
		{"method", "POST", "/static", 405},
	} {
		b.Run(tc.name, func(b *testing.B) {
			base := httptest.NewRequest(tc.method, tc.path, nil)
			base.Header.Set("Content-Type", "application/json")
			w := &benchWriter{header: make(http.Header)}

			var req http.Request
			b.ReportAllocs()
			for b.Loop() {
				req = *base
				if tc.name == "bind" {
					req.Body = io.NopCloser(strings.NewReader(`{"name":"Ada","page":42,"active":true}`))
				}

				clear(w.header)
				w.status = 0
				kernel.ServeHTTP(w, &req)
				if w.status != tc.code {
					b.Fatalf("status %d", w.status)
				}
			}
		})
	}
}
