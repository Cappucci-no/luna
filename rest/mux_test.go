package rest_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine/native"
	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

// quietLogs silences the process logger for one test. The framework logs through
// slog.Default, so a test captures output by installing a handler here.
func quietLogs(t *testing.T) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

// captureLogs routes the process logger into buffer for one test.
func captureLogs(t *testing.T, buffer *bytes.Buffer) {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(buffer, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
}

// newMux builds a Mux with quiet logging for route registration in a test.
func newMux(options ...rest.Options) *rest.Mux {
	opts := rest.Options{}
	if len(options) != 0 {
		opts = options[0]
	}

	return rest.New(opts)
}

// serveStandard registers mux's routes on the standard engine and returns it.
func serveStandard(t *testing.T, mux *rest.Mux) *native.Standard {
	t.Helper()

	engine, err := native.NewStandard()
	if err != nil {
		t.Fatal(err)
	}
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}

	return engine
}

// serve runs one request through the standard engine.
func serve(engine *native.Standard, method, target, contentType, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)

	return response
}

func TestReplies(t *testing.T) {
	for _, test := range []struct {
		name    string
		handler rest.Handler
		status  int
		body    string
	}{
		{"JSON", func(c *rest.Context) error { return c.JSON(map[string]int{"id": 1}) }, 200, `{"id":1}`},
		{"JSON created", func(c *rest.Context) error { return c.Status(201).JSON("created") }, 201, `"created"`},
		{"Text", func(c *rest.Context) error { return c.Text("hello") }, 200, "hello"},
		{"HTML", func(c *rest.Context) error { return c.HTML("<b>hi</b>") }, 200, "<b>hi</b>"},
		{"NoContent", func(c *rest.Context) error { return c.NoContent() }, 204, ""},
		{"ResetContent", func(c *rest.Context) error { return c.Status(205).Text("omitted") }, 205, ""},
		{"NotModified", func(c *rest.Context) error { return c.Status(304).Text("omitted") }, 304, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.NewRouter().Get("/", test.handler)
			engine := serveStandard(t, mux)

			response := serve(engine, "GET", "/", "", "")
			if response.Code != test.status || response.Body.String() != test.body {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestParams(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/users/{id}", func(c *rest.Context) error {
		return c.Text(c.Req.Param("id"))
	})
	engine := serveStandard(t, mux)

	response := serve(engine, "GET", "/users/a%2Fb", "", "")
	if response.Code != 200 || response.Body.String() != "a/b" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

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
	engine := serveStandard(t, mux)

	response := serve(engine, "GET", "/api/users/1", "", "")
	if response.Code != 200 || response.Body.String() != "1" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}

	want := "global before,group before,route before,handler,route after,group after,global after"
	if strings.Join(calls, ",") != want {
		t.Fatalf("calls: %v", calls)
	}
}

func TestStandardMissesUseStandardSemantics(t *testing.T) {
	for _, test := range []struct {
		name   string
		method string
		path   string
		status int
		body   string
		allow  string
	}{
		{"missing route", "GET", "/missing", 404, "404 page not found\n", ""},
		{"method mismatch", "POST", "/users", 405, "Method Not Allowed\n", "GET, HEAD"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.NewRouter().Get("/users", func(c *rest.Context) error { return c.NoContent() })
			engine := serveStandard(t, mux)

			response := serve(engine, test.method, test.path, "", "")
			if response.Code != test.status || response.Body.String() != test.body {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}

			if test.allow != "" && response.Header().Get("Allow") != test.allow {
				t.Fatalf("Allow: %q", response.Header().Get("Allow"))
			}
		})
	}
}

func TestBusinessErrorBecomesJSON500(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/", func(c *rest.Context) error { return errors.New("secret") })
	engine := serveStandard(t, mux)

	response := serve(engine, "GET", "/", "", "")
	if response.Code != 500 || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

type createUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (f *createUser) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required),
		rule.Field(&f.Email, rule.Required, rule.Email),
	)
}

func TestJSONBinding(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Post("/users", func(c *rest.Context) error {
		input := new(createUser)
		if err := c.Req.BindInto(input); err != nil {
			return err
		}

		return c.JSON(input)
	})
	engine := serveStandard(t, mux)

	response := serve(engine, "POST", "/users", "application/json", `{"name":"Ada","email":"ada@example.com"}`)
	if response.Code != 200 || response.Body.String() != `{"name":"Ada","email":"ada@example.com"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestValidationErrorBecomes422(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Post("/users", func(c *rest.Context) error {
		_, err := c.Req.Validate[createUser]()

		return err
	})
	engine := serveStandard(t, mux)

	response := serve(engine, "POST", "/users", "application/json", `{"email":"bad"}`)
	if response.Code != 422 {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
}

func TestRouteRegistrationFreezesOnEngineBuild(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/", func(c *rest.Context) error { return c.NoContent() })
	serveStandard(t, mux)

	defer func() {
		recovered := recover()
		message, ok := recovered.(string)
		if !ok || !strings.Contains(message, "routes must be registered") {
			t.Fatalf("late registration panic = %v", recovered)
		}
	}()

	mux.NewRouter().Get("/late", func(c *rest.Context) error { return c.NoContent() })
}

func TestConcurrentRequests(t *testing.T) {
	mux := newMux()
	mux.NewRouter().Get("/users/{id}", func(c *rest.Context) error { return c.Text(c.Req.Param("id")) })
	engine := serveStandard(t, mux)

	var group sync.WaitGroup
	for i := range 32 {
		group.Go(func() {
			id := strconv.Itoa(i)
			response := serve(engine, "GET", "/users/"+id, "", "")
			if response.Code != 200 || response.Body.String() != id {
				t.Errorf("concurrent: %d %q", response.Code, response.Body.String())
			}
		})
	}

	group.Wait()
}
