package rest

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDefaultFrameworkErrors(t *testing.T) {
	for _, test := range []struct {
		name, method, path, contentType, body, allow string
		limit                                        int64
		code                                         int
	}{
		{"bad JSON", "POST", "/users", "application/json", "{", "", 1024, 400},
		{"missing route", "GET", "/missing", "", "", "", 1024, 404},
		{"method mismatch", "POST", "/users/1", "", "", "GET, HEAD", 1024, 405},
		{"body too large", "POST", "/users", "application/json", `{"name":"Luna"}`, "", 4, 413},
		{"unsupported type", "POST", "/users", "text/plain", "Luna", "", 1024, 415},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := Options{Configure: func(c *Config) { c.MaxBodyBytes = test.limit }}
			app := New(options)
			app.Get("/users/{id}", func(c *Context) error { return c.NoContent() })
			app.Post("/users", func(c *Context) error {
				var input struct {
					Name string `json:"name"`
				}
				if err := c.Req.BindInto(&input); err != nil {
					return err
				}

				return c.JSON(input)
			})

			response := perform(app, test.method, test.path, test.contentType, test.body)
			if response.Code != test.code {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}

			if test.allow != "" && response.Header().Get("Allow") != test.allow {
				t.Fatalf("Allow: %q", response.Header().Get("Allow"))
			}
		})
	}
}

func TestCustomErrorHandlerMapsPrivateStatusCode(t *testing.T) {
	app := kernelTestApp()
	app.SetErrorHandler(func(c *Context, err error) {
		var status interface{ StatusCode() int }
		if !errors.As(err, &status) {
			t.Fatalf("no status: %v", err)
		}

		_ = c.Status(status.StatusCode()).JSON(map[string]string{"message": "custom"})
	})
	app.Get("/users/{id}", func(c *Context) error { return c.NoContent() })

	for _, test := range []struct {
		method, path string
		code         int
		body         string
		allow        string
	}{
		{"GET", "/missing", 404, `{"message":"custom"}`, ""},
		{"POST", "/users/1", 405, "", "GET, HEAD"},
	} {
		t.Run(test.method+" "+test.path, func(t *testing.T) {
			response := perform(app, test.method, test.path, "", "")
			if response.Code != test.code {
				t.Fatalf("status: %d", response.Code)
			}

			if test.body != "" && response.Body.String() != test.body {
				t.Fatalf("body: %s", response.Body.String())
			}

			if test.allow != "" && response.Header().Get("Allow") != test.allow {
				t.Fatalf("Allow: %q", response.Header().Get("Allow"))
			}
		})
	}
}

func TestErrorHandlerOutcome(t *testing.T) {
	for _, test := range []struct {
		name       string
		handler    ErrorHandler
		route      Handler
		wantStatus int
		wantBody   string
	}{
		{
			"writes nothing still fails",
			func(*Context, error) {},
			func(*Context) error { return errors.New("数据库挂了") },
			http.StatusInternalServerError,
			"",
		},
		{
			"encoding failure still fails",
			func(c *Context, _ error) { _ = c.JSON(make(chan int)) },
			func(*Context) error { return errors.New("boom") },
			http.StatusInternalServerError,
			"",
		},
		{
			"declared response is kept",
			func(c *Context, _ error) {
				_ = c.Status(http.StatusTeapot).JSON(map[string]string{"message": "custom"})
			},
			func(*Context) error { return errors.New("boom") },
			http.StatusTeapot,
			`{"message":"custom"}`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := kernelTestApp()
			app.SetErrorHandler(test.handler)
			app.Get("/", test.route)

			response := perform(app, "GET", "/", "", "")
			if response.Code != test.wantStatus {
				t.Fatalf("status: %d %s", response.Code, response.Body.String())
			}

			if response.Body.String() != test.wantBody {
				t.Fatalf("body: %q", response.Body.String())
			}
		})
	}
}

func TestDefaultErrorHandlerKeepsCommittedBody(t *testing.T) {
	app := kernelTestApp()
	app.Get("/committed", func(c *Context) error {
		return c.StreamFunc(func(w http.ResponseWriter) error {
			_, _ = io.WriteString(w, "sent")

			return errors.New("late")
		})
	})

	response := perform(app, "GET", "/committed", "", "")
	if response.Code != 200 || response.Body.String() != "sent" {
		t.Fatalf("committed: %d %q", response.Code, response.Body.String())
	}
}

func TestErrorsArePublicOnlyWhenDeclared(t *testing.T) {
	for _, test := range []struct {
		name    string
		handler Handler
		status  int
		message string
	}{
		{"wrapped HTTP", func(c *Context) error {
			return fmt.Errorf("private wrapper: %w", &httpError{code: 404, cause: errors.New("private cause")})
		}, 404, "Not Found"},
		{"empty HTTP message", func(c *Context) error {
			return &httpError{code: 403}
		}, 403, "Forbidden"},
		{"ordinary error", func(c *Context) error {
			c.Header("Content-Length", "999")

			return errors.New("private secret")
		}, 500, "Internal Server Error"},
		{"panic", func(c *Context) error { panic("private secret") }, 500, "Internal Server Error"},
		{"panic with HTTP error", func(c *Context) error { panic(&httpError{code: 404, cause: errors.New("private secret")}) }, 500, "Internal Server Error"},
		{"encoding failure", func(c *Context) error { return c.JSON(make(chan int)) }, 500, "Internal Server Error"},
	} {
		t.Run(test.name, func(t *testing.T) {
			router := New(testOptions())
			router.Get("/", test.handler)

			response := perform(router, "GET", "/", "", "")
			if response.Code != test.status || !strings.Contains(response.Body.String(), test.message) ||
				strings.Contains(response.Body.String(), "private") || response.Header().Get("Content-Length") == "999" {
				t.Fatalf("response: %d %s %v", response.Code, response.Body.String(), response.Header())
			}
		})
	}
}
