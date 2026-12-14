package rest

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type recordingEngine struct {
	*http.ServeMux
	patterns []string
	calls    atomic.Int64
}

func (e *recordingEngine) Handle(pattern string, handler http.Handler) {
	e.patterns = append(e.patterns, pattern)
	e.ServeMux.Handle(pattern, handler)
}

func (e *recordingEngine) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	e.calls.Add(1)
	e.ServeMux.ServeHTTP(writer, request)
}

// kernelTestApp returns a Kernel with a discard logger for quiet tests.
func kernelTestApp() *Kernel {
	var options Options
	options.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))

	return New(options)
}

func TestInjectedEnginePreservesRoutingAndErrors(t *testing.T) {
	engine := &recordingEngine{ServeMux: http.NewServeMux()}
	app := New(Options{Engine: engine, Middleware: func(chain *Chain) {
		chain.Append(func(c *Context, next Handler) error {
			c.Header("X-Global", "yes")

			return next(c)
		})
	}})

	errorCalls := 0
	app.SetErrorHandler(func(c *Context, err error) {
		errorCalls++
		code := err.(interface{ StatusCode() int }).StatusCode()

		_ = c.Status(code).JSON(map[string]string{"message": "custom"})
	})
	app.Host("api.example.com").Prefix("/api").Middleware(func(c *Context, next Handler) error {
		c.Header("X-Group", "yes")

		return next(c)
	}).Group(func(api *Router) {
		api.Get("/users/{id}", func(c *Context) error {
			return c.Text(c.Req.Param("id") + " " + c.Req.Pattern)
		}).Middleware(func(c *Context, next Handler) error {
			c.Header("X-Route", "yes")

			return next(c)
		})
	})
	app.HandleFunc("/native", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "native")
	})
	app.Get("/docs/", func(c *Context) error { return c.NoContent() })

	if !reflect.DeepEqual(engine.patterns, []string{"GET api.example.com/api/users/{id}", "/native", "GET /docs/"}) {
		t.Fatalf("registrations bypassed engine: %v", engine.patterns)
	}

	native := http.NewServeMux()
	native.HandleFunc("GET /docs/", func(http.ResponseWriter, *http.Request) {})
	redirect := httptest.NewRecorder()
	native.ServeHTTP(redirect, httptest.NewRequest("GET", "/docs", nil))

	for _, test := range []struct {
		method, target, body string
		code, calls          int
	}{
		{"GET", "http://api.example.com/api/users/a%2Fb", "a/b GET api.example.com/api/users/{id}", 200, 1},
		{"GET", "/native", "native", 202, 1},
		{"GET", "/missing", `{"message":"custom"}`, 404, 1},
		{"POST", "http://api.example.com/api/users/alice", `{"message":"custom"}`, 405, 1},
		{"GET", "/docs", redirect.Body.String(), redirect.Code, 1},
	} {
		t.Run(test.method+" "+test.target, func(t *testing.T) {
			before := engine.calls.Load()
			response := httptest.NewRecorder()
			app.ServeHTTP(response, httptest.NewRequest(test.method, test.target, nil))

			if response.Code != test.code || response.Header().Get("X-Global") != "yes" || engine.calls.Load()-before != int64(test.calls) {
				t.Fatalf("%s %s: code=%d headers=%v engine calls=%d", test.method, test.target, response.Code, response.Header(), engine.calls.Load()-before)
			}

			if response.Body.String() != test.body {
				t.Fatalf("body: %q", response.Body.String())
			}

			if test.code == 200 && (response.Header().Get("X-Group") != "yes" || response.Header().Get("X-Route") != "yes") {
				t.Fatal("scoped middleware bypassed")
			}

			if test.code == 405 && response.Header().Get("Allow") != "GET, HEAD" {
				t.Fatalf("Allow: %q", response.Header().Get("Allow"))
			}

			if (test.code == 404 || test.code == 405) && response.Header().Get("X-Content-Type-Options") != "" {
				t.Fatal("intercepted engine error headers leaked into custom response")
			}

			if test.target == "/docs" && response.Header().Get("Location") != redirect.Header().Get("Location") {
				t.Fatalf("Location: %q", response.Header().Get("Location"))
			}
		})
	}

	if errorCalls != 2 {
		t.Fatalf("error handler calls: %d", errorCalls)
	}
}

func TestEngineRedirectMatchesStandardHeadersAndBody(t *testing.T) {
	for _, test := range []struct {
		name        string
		method      string
		path        string
		contentType string
	}{
		{"query", "GET", "/docs?sort=name", ""},
		{"head", "HEAD", "/docs", ""},
		{"clean path", "GET", "/docs//item?sort=name", ""},
		{"custom content type", "GET", "/docs?sort=name", "application/custom"},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := &recordingEngine{ServeMux: http.NewServeMux()}
			app := New(Options{Engine: engine, Middleware: func(chain *Chain) {
				chain.Append(func(c *Context, next Handler) error {
					c.Header("X-Global", "preserved")
					if test.contentType != "" {
						c.Header("Content-Type", test.contentType)
					}

					return next(c)
				})
			}})
			app.Get("/docs/", func(c *Context) error { return c.NoContent() })

			native := http.NewServeMux()
			native.HandleFunc("GET /docs/", func(http.ResponseWriter, *http.Request) {})

			want, got := httptest.NewRecorder(), httptest.NewRecorder()
			want.Header().Set("X-Global", "preserved")
			if test.contentType != "" {
				want.Header().Set("Content-Type", test.contentType)
			}
			native.ServeHTTP(want, httptest.NewRequest(test.method, test.path, nil))
			app.ServeHTTP(got, httptest.NewRequest(test.method, test.path, nil))

			if got.Code != want.Code || got.Body.String() != want.Body.String() || !reflect.DeepEqual(got.Header(), want.Header()) {
				t.Fatalf("native: %d %q %v; Luna: %d %q %v", want.Code, want.Body.String(), want.Header(), got.Code, got.Body.String(), got.Header())
			}

			if engine.calls.Load() != 1 {
				t.Fatalf("redirect matched %d times", engine.calls.Load())
			}
		})
	}
}

func TestInjectedEngineConcurrentFirstRequests(t *testing.T) {
	engine := &recordingEngine{ServeMux: http.NewServeMux()}
	app := New(Options{Engine: engine})
	app.Get("/users/{id}", func(c *Context) error { return c.Text(c.Req.Param("id")) })

	var workers sync.WaitGroup
	for i := range 32 {
		workers.Go(func() {
			id := fmt.Sprint(i)
			response := httptest.NewRecorder()
			app.ServeHTTP(response, httptest.NewRequest("GET", "/users/"+id, nil))
			if response.Code != 200 || response.Body.String() != id {
				t.Errorf("concurrent response: %d %q", response.Code, response.Body.String())
			}
		})
	}

	workers.Wait()

	if engine.calls.Load() != 32 {
		t.Fatalf("engine calls: %d", engine.calls.Load())
	}
}

func TestRequestReuseDoesNotLeakResponseOrRouteState(t *testing.T) {
	app := New()
	app.Get("/users/{id}", func(c *Context) error {
		if c.Committed() || c.Response.writer.status != 0 {
			t.Fatal("response state leaked from an earlier request")
		}

		return c.Status(http.StatusCreated).Text(c.Req.Param("id"))
	})

	for range 50 {
		for _, test := range []struct {
			method, path, body string
			code               int
		}{
			{"GET", "/users/alice", "alice", 201},
			{"POST", "/users/bob", `{"message":"Method Not Allowed"}`, 405},
			{"GET", "/missing", `{"message":"Not Found"}`, 404},
			{"GET", "/users/carol", "carol", 201},
		} {
			raw := httptest.NewRecorder()
			app.ServeHTTP(raw, httptest.NewRequest(test.method, test.path, nil))

			if raw.Code != test.code || raw.Body.String() != test.body {
				t.Fatalf("%s %s: %d %q", test.method, test.path, raw.Code, raw.Body.String())
			}

			if test.code != 405 && raw.Header().Get("Allow") != "" {
				t.Fatal("Allow header leaked from an earlier response")
			}
		}
	}
}

func TestPanicRecoveryAndAbort(t *testing.T) {
	app := kernelTestApp()
	app.Get("/panic", func(*Context) error { panic("boom") })
	app.Get("/abort", func(*Context) error { panic(http.ErrAbortHandler) })

	if response := perform(app, "GET", "/panic", "", ""); response.Code != 500 || !strings.Contains(response.Body.String(), "Internal Server Error") {
		t.Fatalf("panic: %d %q", response.Code, response.Body.String())
	}

	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Fatal("abort was not forwarded to the server")
		}
	}()

	perform(app, "GET", "/abort", "", "")
}

func TestEmptyHandlerLeavesDefaultStatusToServer(t *testing.T) {
	app := New()
	app.Get("/", func(*Context) error { return nil })

	raw := &headerWriter{header: make(http.Header)}
	app.ServeHTTP(raw, httptest.NewRequest("GET", "/", nil))
	if len(raw.codes) != 0 {
		t.Fatalf("explicit statuses: %v", raw.codes)
	}

	server := httptest.NewServer(app)
	defer server.Close()

	response, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	if response.StatusCode != 200 {
		t.Fatalf("status: %d", response.StatusCode)
	}
}

func TestNativeHandlerIgnoredFlushError(t *testing.T) {
	want := errors.New("flush failed")
	raw := &fastWriter{ResponseRecorder: httptest.NewRecorder(), err: want}
	app := New()

	var got error
	app.SetErrorHandler(func(c *Context, err error) {
		got = err
		c.Status(http.StatusInternalServerError).Text("too late")
	})
	app.Get("/", WrapHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = http.NewResponseController(w).Flush()
	})))
	app.ServeHTTP(raw, httptest.NewRequest("GET", "/", nil))

	if got != want || raw.Code != http.StatusOK || raw.Body.Len() != 0 {
		t.Fatalf("err=%v code=%d body=%q", got, raw.Code, raw.Body.String())
	}
}
