package rest

import (
	"errors"
	"reflect"
	"testing"
)

func TestGlobalMiddlewarePreservesDeclarationOrder(t *testing.T) {
	var calls []string
	mark := func(name string) Middleware {
		return func(c *Context, next Handler) error {
			calls = append(calls, name+" before")
			err := next(c)
			calls = append(calls, name+" after")

			return err
		}
	}

	options := testOptions()
	options.Middleware = func(c *Chain) { c.Append(mark("second"), mark("third")); c.Prepend(mark("first")) }

	app := New(options)
	app.Get("/", func(c *Context) error {
		calls = append(calls, "handler")

		return c.NoContent()
	})

	response := perform(app, "GET", "/", "", "")
	want := []string{"first before", "second before", "third before", "handler", "third after", "second after", "first after"}
	if response.Code != 204 || !reflect.DeepEqual(calls, want) {
		t.Fatalf("response: %d, calls: %v", response.Code, calls)
	}
}

func TestMiddlewareErrorReachesErrorHandlerUnchanged(t *testing.T) {
	denied := errors.New("business authentication failure")

	options := testOptions()
	options.Middleware = func(chain *Chain) {
		chain.Append(func(c *Context, next Handler) error { return denied })
	}

	app := New(options)
	app.Get("/", func(c *Context) error {
		t.Fatal("denied request reached handler")

		return nil
	})

	calls := 0
	app.SetErrorHandler(func(c *Context, err error) {
		calls++
		if err != denied {
			t.Fatalf("error was replaced: %v", err)
		}

		_ = c.Status(401).JSON(map[string]string{"message": "unauthorized"})
	})

	response := perform(app, "GET", "/", "", "")
	if response.Code != 401 || calls != 1 {
		t.Fatalf("response: %d, error handler calls: %d", response.Code, calls)
	}
}

func TestRouterMiddlewareScopesShareExecutionWithoutLeaking(t *testing.T) {
	mark := func(name string) Middleware {
		return func(c *Context, next Handler) error {
			c.Header("X-Order", c.Response.headers().Get("X-Order")+name)

			return next(c)
		}
	}

	options := testOptions()
	global := Chain{mark("G")}
	options.Middleware = func(c *Chain) { *c = global }

	root := New(options)
	global[0] = mark("changed")
	root.Get("/public", func(c *Context) error { return c.NoContent() })

	scope := root.Middleware(mark("A"))
	scope.Get("/private", func(c *Context) error { return c.NoContent() }).Middleware(mark("R")).Middleware(mark("S"))
	scope.Prefix("/api").Get("/child", func(c *Context) error { return c.NoContent() })

	// Discarding a registration scope does not configure global middleware.
	root.Middleware(mark("discarded"))
	root.Get("/later", func(c *Context) error { return c.NoContent() })

	for _, test := range []struct {
		path  string
		order string
		code  int
	}{
		{"/private", "GARS", 204},
		{"/public", "G", 204},
		{"/api/child", "GA", 204},
		{"/later", "G", 204},
		{"/missing", "G", 404},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := perform(root, "GET", test.path, "", "")
			if response.Code != test.code || response.Header().Get("X-Order") != test.order {
				t.Fatalf("%s: status=%d order=%q", test.path, response.Code, response.Header().Get("X-Order"))
			}
		})
	}
}

func TestScopedMiddlewareErrorsDoNotAffectSiblingRoutes(t *testing.T) {
	denied := errors.New("denied")

	root := New(testOptions())
	private := root.Middleware(func(c *Context, next Handler) error { return denied })
	private.Get("/private", func(*Context) error {
		t.Fatal("denied route executed")

		return nil
	})
	root.Get("/public", func(c *Context) error { return c.NoContent() })

	calls := 0
	root.SetErrorHandler(func(c *Context, err error) {
		calls++
		if err != denied {
			t.Fatalf("error was replaced: %v", err)
		}

		_ = c.NoContent()
	})

	for _, path := range []string{"/private", "/public"} {
		if response := perform(root, "GET", path, "", ""); response.Code != 204 {
			t.Fatalf("%s: status=%d", path, response.Code)
		}
	}

	if calls != 1 {
		t.Fatalf("error handler calls=%d", calls)
	}
}
