package fast

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/valyala/fasthttp"

	"github.com/Cappucci-no/luna/rest"
)

// quiet returns a logger that drops output.
func quiet() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// mustNewEngine builds an Engine with default settings for tests.
func mustNewEngine(t *testing.T) *Engine {
	t.Helper()

	engine, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}

	return engine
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

	engine := mustNewEngine(t)
	mux.Handle(engine)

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

// serveHTTP runs a request through the fasthttp server boundary, where the
// configured request body limit is enforced.
func serveHTTP(t *testing.T, mux *rest.Mux, method, target, contentType string, body []byte) reply {
	t.Helper()

	engine := mustNewEngine(t)
	mux.Handle(engine)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	served := make(chan error, 1)
	go func() { served <- engine.srv.Serve(listener) }()
	defer func() {
		_ = engine.srv.ShutdownWithContext(context.Background())
		<-served
	}()

	request := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(request)
	request.Header.SetMethod(method)
	request.SetRequestURI("http://" + listener.Addr().String() + target)
	if contentType != "" {
		request.Header.SetContentType(contentType)
	}
	if body != nil {
		request.SetBody(body)
	}

	response := fasthttp.AcquireResponse()
	defer fasthttp.ReleaseResponse(response)
	if err := fasthttp.Do(request, response); err != nil {
		t.Fatal(err)
	}

	header := make(http.Header)
	response.Header.VisitAll(func(key, value []byte) {
		header.Add(string(key), string(value))
	})

	return reply{status: response.StatusCode(), body: string(response.Body()), header: header}
}

// TestMain silences the process logger: REST writes through slog.Default.
func TestMain(m *testing.M) {
	slog.SetDefault(quiet())
	os.Exit(m.Run())
}

// newMux builds a Mux with optional extra options.
func newMux(configure func(*rest.Options)) *rest.Mux {
	opts := rest.Options{}
	if configure != nil {
		configure(&opts)
	}

	return rest.New(opts)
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

func TestRequestValuesSurviveReuse(t *testing.T) {
	mux := newMux(nil)

	var path, param, method string
	observe := false
	mux.Get("/users/{id}", func(c *rest.Context) error {
		if observe {
			path = c.Req.Path()
			param = c.Req.Param("id")
			method = c.Req.Method()
			observe = false
		}

		return c.NoContent()
	})

	engine := mustNewEngine(t)
	mux.Handle(engine)

	request := fasthttp.AcquireRequest()
	defer fasthttp.ReleaseRequest(request)
	request.Header.SetMethod("GET")

	var ctx fasthttp.RequestCtx
	ctx.Init(request, nil, nil)

	for _, target := range []string{"/users/first", "/users/second", "/users/third"} {
		ctx.Request.SetRequestURI(target)
		if target == "/users/second" {
			observe = true
		}
		engine.dispatch(&ctx)
	}

	if path != "/users/second" || param != "second" || method != "GET" {
		t.Fatalf("values changed after reuse: path=%q param=%q method=%q", path, param, method)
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

	engine := mustNewEngine(t)
	mux.Handle(engine)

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

func TestMultipartMemoryThreshold(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv("TMPDIR", tempDir)

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "data.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte("x"), 64<<10)); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}

	mux := newMux(func(o *rest.Options) {
		o.Config = func(c *rest.Config) { c.MultipartMemory = 1 << 20 }
	})
	mux.Post("/", func(c *rest.Context) error {
		_, header, err := c.Req.FormFile("file")
		if err != nil {
			return err
		}
		entries, err := os.ReadDir(tempDir)
		if err != nil {
			return err
		}

		return c.Text(strconv.Itoa(len(entries)) + ":" + strconv.FormatInt(header.Size, 10))
	})

	got := serveHTTP(t, mux, "POST", "/", form.FormDataContentType(), body.Bytes())
	if got.status != 200 || got.body != "0:65536" {
		t.Fatalf("multipart threshold: %d %q", got.status, got.body)
	}
}

func TestFileFromFS(t *testing.T) {
	mux := newMux(func(o *rest.Options) {
		o.Files = fstest.MapFS{"hello.txt": &fstest.MapFile{Data: []byte("hello")}}
	})
	mux.Get("/", func(c *rest.Context) error { return c.File("hello.txt") })

	got := dispatch(t, mux, "GET", "/", "", nil)
	if got.status != 200 || got.body != "hello" {
		t.Fatalf("file: %d %q", got.status, got.body)
	}
}

func TestFormBodyLimit(t *testing.T) {
	mux := newMux(func(o *rest.Options) { o.Config = func(c *rest.Config) { c.MaxBodyBytes = 4 } })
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
			got := serveHTTP(t, mux, "POST", "/", test.contentType, test.body)
			if got.status != http.StatusRequestEntityTooLarge {
				t.Fatalf("form limit: %d %q", got.status, got.body)
			}
		})
	}
}

func TestMuxConfiguresFastServerBodyLimit(t *testing.T) {
	mux := newMux(func(o *rest.Options) { o.Config = func(c *rest.Config) { c.MaxBodyBytes = 1234 } })
	engine := mustNewEngine(t)
	mux.Handle(engine)

	if got := engine.srv.MaxRequestBodySize; got != 1234 {
		t.Fatalf("server body limit: %d", got)
	}
}
