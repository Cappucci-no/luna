package fast

import (
	"io"
	"log/slog"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/valyala/fasthttp"

	"github.com/Cappucci-no/luna/rest"
)

// quiet returns a logger that drops output.
func quiet() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// reply is one dispatched response, copied out of the fasthttp response.
type reply struct {
	status int
	body   string
	header http.Header
}

// dispatch builds an engine for mux and runs one request through it.
func dispatch(t *testing.T, mux *rest.Mux, method, target, contentType string, body []byte) reply {
	t.Helper()

	engine := NewEngine()
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}

	request := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(request)

	request.Header.SetMethod(method)
	request.SetRequestURI(target)
	if contentType != "" {
		request.Header.SetContentType(contentType)
	}
	if body != nil {
		request.SetBody(body)
	}

	var ctx fasthttp.RequestCtx
	ctx.Init(request, nil, nil)
	engine.dispatch(&ctx)

	header := make(http.Header)
	ctx.Response.Header.VisitAll(func(key, value []byte) {
		header.Add(string(key), string(value))
	})

	return reply{status: ctx.Response.StatusCode(), body: string(ctx.Response.Body()), header: header}
}

// newMux builds a Mux with a quiet logger and optional extra configuration.
func newMux(configure func(*rest.Config)) *rest.Mux {
	return rest.New(rest.Options{Config: func(c *rest.Config) {
		c.Logger = quiet()
		if configure != nil {
			configure(c)
		}
	}})
}

func TestRoutingAndParams(t *testing.T) {
	for _, test := range []struct {
		name    string
		pattern string
		target  string
		body    string
	}{
		{"static", "/health", "/health", "ok"},
		{"param", "/users/{id}", "/users/7", "7"},
		{"two params", "/users/{id}/posts/{post}", "/users/7/posts/9", "7-9"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux(nil)
			switch test.name {
			case "two params":
				mux.Get(test.pattern, func(c *rest.Context) error {
					return c.Text(c.Req.Param("id") + "-" + c.Req.Param("post"))
				})
			case "param":
				mux.Get(test.pattern, func(c *rest.Context) error {
					return c.Text(c.Req.Param("id"))
				})
			default:
				mux.Get(test.pattern, func(c *rest.Context) error { return c.Text("ok") })
			}

			got := dispatch(t, mux, "GET", test.target, "", nil)
			if got.status != 200 || got.body != test.body {
				t.Fatalf("response: %d %q", got.status, got.body)
			}
		})
	}
}

func TestStaticWinsOverParam(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/users/{id}", func(c *rest.Context) error { return c.Text("param:" + c.Req.Param("id")) })
	mux.Get("/users/me", func(c *rest.Context) error { return c.Text("static") })

	if got := dispatch(t, mux, "GET", "/users/me", "", nil); got.body != "static" {
		t.Fatalf("static: %q", got.body)
	}

	if got := dispatch(t, mux, "GET", "/users/42", "", nil); got.body != "param:42" {
		t.Fatalf("param: %q", got.body)
	}
}

func TestMissesAndMethodNotAllowed(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/users", func(c *rest.Context) error { return c.NoContent() })

	if got := dispatch(t, mux, "GET", "/missing", "", nil); got.status != 404 || got.body != "404 page not found\n" {
		t.Fatalf("404: %d %q", got.status, got.body)
	}

	got := dispatch(t, mux, "POST", "/users", "", nil)
	if got.status != 405 || got.body != "Method Not Allowed\n" || got.header.Get("Allow") != "GET, HEAD" {
		t.Fatalf("405: %d %q allow=%q", got.status, got.body, got.header.Get("Allow"))
	}
}

func TestQueryAndHeaders(t *testing.T) {
	mux := newMux(nil)
	mux.Get("/search", func(c *rest.Context) error {
		return c.JSON(map[string]string{
			"page":   c.Req.Query("page"),
			"accept": c.Req.Header("X-Token"),
		})
	})

	request := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(request)
	request.Header.SetMethod("GET")
	request.SetRequestURI("/search?page=2")
	request.Header.Set("X-Token", "abc")

	engine := NewEngine()
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}

	var ctx fasthttp.RequestCtx
	ctx.Init(request, nil, nil)
	engine.dispatch(&ctx)

	if body := string(ctx.Response.Body()); body != `{"accept":"abc","page":"2"}` {
		t.Fatalf("body: %q", body)
	}
}

func TestFormParsing(t *testing.T) {
	mux := newMux(nil)
	mux.Post("/", func(c *rest.Context) error {
		var input struct {
			Name string `form:"name"`
		}
		if err := c.Req.BindFormInto(&input); err != nil {
			return err
		}

		return c.Text(input.Name)
	})

	got := dispatch(t, mux, "POST", "/", "application/x-www-form-urlencoded", []byte("name=Luna"))
	if got.status != 200 || got.body != "Luna" {
		t.Fatalf("form: %d %q", got.status, got.body)
	}
}

func TestFileFromFSIsUnsupported(t *testing.T) {
	mux := newMux(func(c *rest.Config) {
		c.Files = fstest.MapFS{"hello.txt": &fstest.MapFile{Data: []byte("hello")}}
	})
	mux.Get("/", func(c *rest.Context) error { return c.File("hello.txt") })

	got := dispatch(t, mux, "GET", "/", "", nil)
	if got.status != 500 {
		t.Fatalf("expected framework error reply, got %d %q", got.status, got.body)
	}
}

func TestFormBodyLimit(t *testing.T) {
	mux := newMux(func(c *rest.Config) { c.MaxBodyBytes = 4 })
	mux.Post("/", func(c *rest.Context) error {
		var input struct {
			Name string `form:"name"`
		}
		if err := c.Req.BindFormInto(&input); err != nil {
			return err
		}

		return c.Text(input.Name)
	})

	for _, test := range []struct {
		name, contentType string
		body              []byte
	}{
		{"urlencoded", "application/x-www-form-urlencoded", []byte("name=Luna")},
		{"multipart", "multipart/form-data; boundary=luna", []byte("--luna\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\nLuna\r\n--luna--\r\n")},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := dispatch(t, mux, "POST", "/", test.contentType, test.body)
			if got.status != http.StatusRequestEntityTooLarge {
				t.Fatalf("form limit: %d %q", got.status, got.body)
			}
		})
	}
}

func TestMuxConfiguresFastServerBodyLimit(t *testing.T) {
	mux := newMux(func(c *rest.Config) { c.MaxBodyBytes = 1234 })
	engine := NewEngine()
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}

	if got := engine.server().MaxRequestBodySize; got != 1234 {
		t.Fatalf("server body limit: %d", got)
	}
}
