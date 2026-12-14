package rest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestResponseHelpers(t *testing.T) {
	for _, test := range []struct {
		name    string
		handler Handler
		status  int
		body    string
	}{
		{"JSON default", func(c *Context) error { return c.JSON(map[string]int{"id": 1}) }, 200, `{"id":1}`},
		{"JSON created", func(c *Context) error { return c.Status(201).JSON("created") }, 201, `"created"`},
		{"text", func(c *Context) error { return c.Text("hello") }, 200, "hello"},
		{"HTML", func(c *Context) error { return c.HTML("<b>hello</b>") }, 200, "<b>hello</b>"},
		{"no content", func(c *Context) error { return c.NoContent() }, 204, ""},
		{"reset content", func(c *Context) error { return c.Status(205).Text("omitted") }, 205, ""},
		{"not modified", func(c *Context) error { return c.Status(304).Text("omitted") }, 304, ""},
		{"stream", func(c *Context) error { return c.Stream(strings.NewReader("streamed"), "text/plain") }, 200, "streamed"},
	} {
		t.Run(test.name, func(t *testing.T) {
			router := New(testOptions())
			router.Get("/", test.handler)

			response := perform(router, "GET", "/", "", "")
			if response.Code != test.status || response.Body.String() != test.body {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestCommittedErrorsDoNotReplaceBody(t *testing.T) {
	app := New(testOptions())
	app.Get("/", func(c *Context) error {
		return c.StreamFunc(func(w http.ResponseWriter) error {
			if _, err := io.WriteString(w, "already sent"); err != nil {
				return err
			}

			return errors.New("must not be appended")
		})
	})

	response := perform(app, "GET", "/", "", "")
	if response.Code != 200 || response.Body.String() != "already sent" {
		t.Fatalf("committed response changed: %d %s", response.Code, response.Body)
	}
}

func TestContentMethodsReplaceBodyAndKeepProperties(t *testing.T) {
	app := New(testOptions())
	app.Get("/", func(c *Context) error {
		// A failed encoding leaves nothing behind, and the next body wins.
		if err := c.JSON(make(chan int)); err == nil {
			t.Fatal("expected an encoding error")
		}

		return c.Text("replacement")
	})

	response := perform(app, "GET", "/", "", "")
	if response.Code != 200 || response.Body.String() != "replacement" || response.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("response: %d %v %q", response.Code, response.Header(), response.Body)
	}
}

func TestReplacingBodyKeepsStatusAndHeaders(t *testing.T) {
	app := New(testOptions())
	app.Get("/", func(c *Context) error {
		c.Status(201).Header("X-Keep", "yes")

		return c.JSON(map[string]string{"ok": "true"})
	})

	response := perform(app, "GET", "/", "", "")
	if response.Code != 201 || response.Header().Get("X-Keep") != "yes" || response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("response: %d %v %q", response.Code, response.Header(), response.Body)
	}
}

type rendererFunc func(context.Context, io.Writer, string, any) error

func (f rendererFunc) Render(ctx context.Context, w io.Writer, name string, data any) error {
	return f(ctx, w, name, data)
}

func TestTemplateFailureDoesNotCommitPartialHTML(t *testing.T) {
	options := testOptions()
	options.Renderer = rendererFunc(func(_ context.Context, w io.Writer, _ string, _ any) error {
		fmt.Fprint(w, "partial private template")

		return errors.New("template failure")
	})

	router := New(options)
	router.Get("/", func(c *Context) error { return c.Render("page", nil) })

	response := perform(router, "GET", "/", "", "")
	if response.Code != 500 || strings.Contains(response.Body.String(), "partial") {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestRealHTTPHeadRangeAndFlush(t *testing.T) {
	options := testOptions()
	options.Files = fstest.MapFS{"report.txt": {Data: []byte("abcdef")}}

	router := New(options)
	router.Get("/users/{id}", func(c *Context) error { return c.JSON(map[string]string{"id": c.Req.Param("id")}) })
	router.Get("/download", func(c *Context) error { return c.Download("report.txt", "年度报告.txt") })
	router.Get("/events", func(c *Context) error {
		c.Header("Content-Type", "text/event-stream")

		return c.StreamFunc(func(w http.ResponseWriter) error {
			if _, err := io.WriteString(w, "data: hello\n\n"); err != nil {
				return err
			}

			return http.NewResponseController(w).Flush()
		})
	})

	server := httptest.NewServer(router)
	defer server.Close()

	response, err := server.Client().Head(server.URL + "/users/1")
	if err != nil {
		t.Fatal(err)
	}

	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || len(body) != 0 || response.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("HEAD: %d %q %v", response.StatusCode, body, err)
	}

	request, err := http.NewRequest("GET", server.URL+"/download", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", "bytes=1-3")

	response, err = server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}

	body, err = io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 206 || string(body) != "bcd" ||
		!strings.Contains(response.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("range: %d %q %v", response.StatusCode, body, err)
	}

	response, err = server.Client().Get(server.URL + "/events")
	if err != nil {
		t.Fatal(err)
	}

	body, err = io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 || string(body) != "data: hello\n\n" {
		t.Fatalf("stream: %d %q %v", response.StatusCode, body, err)
	}
}

func TestEncodedResponsesSkipUnusedWork(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   int
		render Handler
	}{
		{"json/204", 204, func(c *Context) error { return c.Status(204).JSON(make(chan int)) }},
		{"xml/204", 204, func(c *Context) error { return c.Status(204).XML(make(chan int)) }},
		{"render/204", 204, func(c *Context) error { return c.Status(204).Render("page", nil) }},
		{"json/205", 205, func(c *Context) error { return c.Status(205).JSON(make(chan int)) }},
		{"xml/205", 205, func(c *Context) error { return c.Status(205).XML(make(chan int)) }},
		{"render/205", 205, func(c *Context) error { return c.Status(205).Render("page", nil) }},
		{"json/304", 304, func(c *Context) error { return c.Status(304).JSON(make(chan int)) }},
		{"xml/304", 304, func(c *Context) error { return c.Status(304).XML(make(chan int)) }},
		{"render/304", 304, func(c *Context) error { return c.Status(304).Render("page", nil) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := testOptions()
			options.Renderer = rendererFunc(func(context.Context, io.Writer, string, any) error {
				t.Fatal("unexpected template rendering")

				return nil
			})

			app := New(options)
			app.Get("/", test.render)

			response := perform(app, "GET", "/", "", "")
			if response.Code != test.code || response.Body.Len() != 0 {
				t.Fatalf("got %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestStandardResponsesPropagateWriteFailures(t *testing.T) {
	want := errors.New("connection lost")

	options := testOptions()
	options.Files = fstest.MapFS{"report.txt": {Data: []byte("abcdef")}}
	app := New(options)
	app.Get("/file", func(c *Context) error { return c.File("report.txt") })
	app.Get("/download", func(c *Context) error { return c.Download("report.txt", "download.txt") })
	app.Get("/docs/", func(c *Context) error { return c.NoContent() })
	app.HandleFunc("/native", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "abcdef") })

	calls := 0
	app.SetErrorHandler(func(c *Context, err error) {
		calls++
		if err != want || !c.Committed() {
			t.Fatalf("unexpected write failure: %v", err)
		}
	})

	for _, path := range []string{"/file", "/download", "/docs", "/native"} {
		t.Run(path, func(t *testing.T) {
			calls = 0
			raw := &fastWriter{ResponseRecorder: httptest.NewRecorder(), err: want}
			app.ServeHTTP(raw, httptest.NewRequest("GET", path, nil))
			if calls != 1 {
				t.Fatalf("%s: %d error calls", path, calls)
			}

			perform(app, "GET", path, "", "")
			if calls != 1 {
				t.Fatalf("%s: stale error", path)
			}
		})
	}
}

func TestResponseFinalizedAfterMiddleware(t *testing.T) {
	options := testOptions()
	options.Middleware = func(chain *Chain) {
		chain.Append(func(c *Context, next Handler) error {
			c.Cookie(&http.Cookie{Name: "global", Value: "1"})
			if err := next(c); err != nil {
				return err
			}

			if c.Committed() || c.Response.writer.Header().Get("X-ID") != "" {
				t.Fatal("response published inside middleware")
			}

			c.Header("X-ID", "outer").Cookie(&http.Cookie{Name: "outer", Value: "3"}).Status(http.StatusCreated)

			return nil
		})
	}

	app := New(options)
	app.Get("/", func(c *Context) error {
		c.Status(202).Header("X-ID", "inner").Header("Content-Type", "application/vnd.luna+json").Cookie(&http.Cookie{Name: "inner", Value: "2"})

		return c.JSON(map[string]int{"id": 42})
	})

	response := perform(app, "GET", "/", "", "")
	if response.Code != 201 || response.Body.String() != `{"id":42}` || response.Header().Get("X-ID") != "outer" ||
		response.Header().Get("Content-Type") != "application/vnd.luna+json" ||
		strings.Join(response.Header().Values("Set-Cookie"), ",") != "global=1,inner=2,outer=3" {
		t.Fatalf("unexpected response %d %v %q", response.Code, response.Header(), response.Body)
	}
}

func TestPendingBodyDiscardedHeadersKeptOnFailure(t *testing.T) {
	// Each case drives the handler to fail differently; denied is the sentinel
	// the handler returns and the middleware returns for the middleware case.
	for _, test := range []struct {
		name string
		fail func(c *Context, denied error) error
	}{
		{"handler", func(_ *Context, denied error) error { return denied }},
		{"middleware", func(c *Context, _ error) error { return c.JSON(map[string]int{"id": 1}) }},
		{"marshal", func(c *Context, _ error) error { return c.JSON(make(chan int)) }},
		{"panic", func(_ *Context, _ error) error { panic("discard") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			denied := errors.New("denied")

			options := testOptions()
			options.Middleware = func(chain *Chain) {
				chain.Append(func(c *Context, next Handler) error {
					c.Header("X-Global", "keep")
					err := next(c)
					if test.name == "middleware" {
						return denied
					}

					return err
				})
			}

			app := New(options)
			calls := 0
			app.SetErrorHandler(func(c *Context, err error) {
				calls++
				if c.Committed() || err == nil {
					t.Fatalf("invalid failure state %v", err)
				}

				if (test.name == "middleware" || test.name == "handler") && err != denied {
					t.Fatalf("lost cause %v", err)
				}

				_ = c.Status(409).Text("replacement")
			})
			app.Get("/", func(c *Context) error {
				c.Status(201).Header("X-Handler", "keep").Cookie(&http.Cookie{Name: "secret", Value: "keep"})

				return test.fail(c, denied)
			})

			response := perform(app, "GET", "/", "", "")
			if calls != 1 || response.Code != 409 || response.Body.String() != "replacement" {
				t.Fatalf("%d calls, %d %q %v", calls, response.Code, response.Body.String(), response.Header())
			}

			// Headers set through Header survive the error reply, but the
			// handler's declared body, status and content type are replaced.
			if response.Header().Get("X-Handler") != "keep" || response.Header().Get("X-Global") != "keep" ||
				response.Header().Get("Set-Cookie") == "" {
				t.Fatalf("headers lost on failure: %v", response.Header())
			}
		})
	}
}

func TestDirectAndReplacementResponses(t *testing.T) {
	app := New(testOptions())
	app.Get("/stream", func(c *Context) error {
		// A failed encoding declares nothing, so the stream sets its own type.
		if err := c.JSON(make(chan int)); err == nil {
			t.Fatal("expected an encoding error")
		}

		return c.Stream(strings.NewReader("stream"), "text/plain")
	})
	app.Get("/redirect", func(c *Context) error {
		return c.Status(303).Header("X-Redirect", "yes").Redirect("/login")
	})

	for _, test := range []struct {
		path     string
		body     string
		code     int
		location string
	}{
		{"/stream", "stream", 200, ""},
		{"/redirect", "", 303, "/login"},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := perform(app, "GET", test.path, "", "")
			if response.Code != test.code || response.Body.String() != test.body {
				t.Fatalf("%s: %d %v %q", test.path, response.Code, response.Header(), response.Body)
			}

			if test.location != "" && response.Header().Get("Location") != test.location {
				t.Fatalf("Location: %q", response.Header().Get("Location"))
			}
		})
	}
}

func TestProducerRunsOnlyAfterMiddleware(t *testing.T) {
	for _, test := range []struct {
		kind    string
		install func(app *Kernel, send func(http.ResponseWriter) error)
	}{
		{"file", func(app *Kernel, _ func(http.ResponseWriter) error) {
			app.Get("/", func(c *Context) error { return c.File("a.txt") })
		}},
		{"download", func(app *Kernel, _ func(http.ResponseWriter) error) {
			app.Get("/", func(c *Context) error { return c.Download("a.txt", "report.txt") })
		}},
		{"reader", func(app *Kernel, _ func(http.ResponseWriter) error) {
			app.Get("/", func(c *Context) error { return c.Stream(strings.NewReader("hello"), "text/plain") })
		}},
		{"callback", func(app *Kernel, send func(http.ResponseWriter) error) {
			app.Get("/", func(c *Context) error { return c.StreamFunc(send) })
		}},
		{"native", func(app *Kernel, send func(http.ResponseWriter) error) {
			app.Get("/", func(c *Context) error {
				return c.ServeHTTP(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _ = send(w) }))
			})
		}},
		{"wrapped", func(app *Kernel, send func(http.ResponseWriter) error) {
			app.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _ = send(w) })
		}},
	} {
		t.Run(test.kind, func(t *testing.T) {
			options := testOptions()
			options.Files = fstest.MapFS{"a.txt": {Data: []byte("hello")}}

			exited := false
			options.Middleware = func(chain *Chain) {
				chain.Append(func(c *Context, next Handler) error {
					err := next(c)
					if c.Committed() {
						t.Fatal("early commit")
					}

					exited = true
					c.Header("X-After", "ok").Status(201)

					return err
				})
			}

			send := func(w http.ResponseWriter) error {
				if !exited {
					t.Fatal("early producer")
				}

				w.Header().Set("X-Producer", "yes")
				_, err := io.WriteString(w, "hello")

				return err
			}

			app := New(options)
			test.install(app, send)

			response := perform(app, "GET", "/", "", "")
			if response.Code != 201 || response.Body.String() != "hello" || response.Result().Header.Get("X-After") != "ok" {
				t.Fatalf("%d %q %v", response.Code, response.Body, response.Header())
			}

			if test.kind == "download" && !strings.Contains(response.Header().Get("Content-Disposition"), "report.txt") {
				t.Fatal("missing filename")
			}

			if (test.kind == "native" || test.kind == "callback" || test.kind == "wrapped") &&
				response.Result().Header.Get("X-Producer") != "yes" {
				t.Fatal("headers committed before producer")
			}
		})
	}
}

func TestProducerFailureRollsBackHeaders(t *testing.T) {
	for _, test := range []struct {
		kind string
		send func(http.ResponseWriter) error
	}{
		{"error", func(http.ResponseWriter) error { return errors.New("private") }},
		{"panic", func(http.ResponseWriter) error { panic("private") }},
	} {
		t.Run(test.kind, func(t *testing.T) {
			app := New(testOptions())
			app.Get("/", func(c *Context) error {
				c.Header("X-Global", "keep")

				return c.Status(201).StreamFunc(func(w http.ResponseWriter) error {
					// The producer writes headers on the writer; a failure must
					// roll them back to the declared response.
					w.Header().Set("X-Global", "overridden")
					w.Header().Set("Content-Disposition", "attachment")

					return test.send(w)
				})
			})

			response := perform(app, "GET", "/", "", "")
			if response.Code != 500 || response.Header().Get("X-Global") != "keep" ||
				response.Header().Get("Content-Disposition") != "" ||
				response.Body.String() != `{"message":"Internal Server Error"}` {
				t.Fatalf("%d %q %v", response.Code, response.Body, response.Header())
			}
		})
	}
}

func TestDiscardedStreamIsNeverRun(t *testing.T) {
	app := New(testOptions())
	send := func(http.ResponseWriter) error {
		t.Fatal("discarded callback executed")

		return nil
	}

	app.Get("/head", func(c *Context) error { return c.StreamFunc(send) })
	app.Get("/empty", func(c *Context) error { return c.Status(204).StreamFunc(send) })
	app.Get("/fail", func(c *Context) error { _ = c.StreamFunc(send); return errors.New("failed") })
	app.Get("/replace", func(c *Context) error { _ = c.StreamFunc(send); return c.NoContent() })

	for _, test := range []struct {
		method, path string
		code         int
	}{
		{"HEAD", "/head", 200},
		{"GET", "/empty", 204},
		{"GET", "/fail", 500},
		{"GET", "/replace", 204},
	} {
		t.Run(test.path, func(t *testing.T) {
			if response := perform(app, test.method, test.path, "", ""); response.Code != test.code {
				t.Fatalf("%s: %d", test.path, response.Code)
			}
		})
	}
}

func TestEngineRedirectReplacement(t *testing.T) {
	for _, test := range []struct {
		name    string
		replace func(c *Context) error
		code    int
		body    string
	}{
		{"text replaces", func(c *Context) error { return c.Text("replaced") }, 200, "replaced"},
		{"status replaces", func(c *Context) error { return c.Status(299).NoContent() }, 299, ""},
		{"header keeps redirect", func(c *Context) error { c.Header("X-Trace", "yes"); return nil }, 307, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := testOptions()
			options.Middleware = func(chain *Chain) {
				chain.Append(func(c *Context, next Handler) error {
					if err := next(c); err != nil {
						return err
					}

					return test.replace(c)
				})
			}

			app := New(options)
			app.Get("/docs/", func(c *Context) error { return c.NoContent() })

			response := perform(app, "GET", "/docs", "", "")
			if response.Code != test.code {
				t.Fatalf("%d %q %v", response.Code, response.Body, response.Header())
			}

			if test.body != "" && response.Body.String() != test.body {
				t.Fatalf("body: %q", response.Body.String())
			}

			if test.name != "header keeps redirect" && response.Header().Get("Location") != "" {
				t.Fatalf("Location survived: %v", response.Header())
			}
		})
	}
}

func TestReturnResponseChain(t *testing.T) {
	cookie := &http.Cookie{Name: "id", Value: "42"}

	for _, test := range []struct {
		path    string
		handler Handler
		code    int
		cookies int
	}{
		{"/json", func(c *Context) error { return c.JSON("ok") }, 200, 0},
		{"/cookie", func(c *Context) error { return c.Cookie(cookie).JSON("ok") }, 200, 1},
		{"/status", func(c *Context) error { return c.Status(201).Cookie(cookie).JSON("ok") }, 201, 1},
		{"/header", func(c *Context) error { return c.Status(201).Cookie(cookie).Header("X-End", "yes").JSON("ok") }, 201, 1},
	} {
		t.Run(test.path, func(t *testing.T) {
			calls := 0
			check := func(c *Context, next Handler) error {
				if err := next(c); err != nil {
					t.Fatalf("next returned %v", err)
				}

				if c.Committed() {
					t.Fatal("committed inside middleware")
				}

				calls++

				return nil
			}

			app := New(Options{Middleware: func(chain *Chain) { chain.Append(check, check) }})
			app.Get(test.path, test.handler).Middleware(check, check)

			response := perform(app, "GET", test.path, "", "")
			if calls != 4 || response.Code != test.code || response.Body.String() != `"ok"` || len(response.Result().Cookies()) != test.cookies {
				t.Fatalf("calls=%d response=%v", calls, response)
			}

			if test.path == "/header" && response.Header().Get("X-End") != "yes" {
				t.Fatal(response.Header())
			}
		})
	}
}

func TestDirectHandlerReturnsNativeError(t *testing.T) {
	var c Context

	var show Handler = func(c *Context) error {
		return c.Status(http.StatusCreated).Header("X-ID", "42").JSON("ok")
	}
	if err := show(&c); err != nil {
		t.Fatalf("direct call: %v", err)
	}

	want := errors.New("denied")
	var fail Handler = func(*Context) error { return want }
	if err := fail(&c); err != want {
		t.Fatalf("error changed: %v", err)
	}
}
