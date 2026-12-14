package rest

import (
	"net/http"
	"reflect"
	"testing"
)

func TestContextPublicSurface(t *testing.T) {
	if _, ok := reflect.TypeFor[Context]().FieldByName("Resp"); ok {
		t.Fatal("Context must not expose a response field")
	}

	field, ok := reflect.TypeFor[Context]().FieldByName("Req")
	if !ok || field.Type != reflect.TypeFor[Request]() {
		t.Fatalf("Context.Req: %+v", field)
	}

	// The fluent chain returns error from the content method only.
	_ = func(c *Context) error {
		return c.Status(201).Header("X-Version", "1").Cookie(&http.Cookie{Name: "a", Value: "b"}).JSON(map[string]int{"id": 1})
	}
}

func TestHeaderAndCookie(t *testing.T) {
	app := New(testOptions())
	app.Get("/", func(c *Context) error {
		return c.
			Header("X-Trace", "yes").
			Cookie(&http.Cookie{Name: "s", Value: "1"}).
			NoContent()
	})

	response := perform(app, "GET", "/", "", "")
	if response.Header().Get("X-Trace") != "yes" || response.Header().Get("Set-Cookie") != "s=1" {
		t.Fatalf("headers: %v", response.Header())
	}
}

func TestHeaderSurvivesErrorReply(t *testing.T) {
	app := New(testOptions())
	app.Get("/", func(c *Context) error {
		c.Header("X-Trace", "yes")

		return errReply
	})

	response := perform(app, "GET", "/", "", "")
	if response.Code != 500 || response.Header().Get("X-Trace") != "yes" {
		t.Fatalf("error reply lost header: %d %v", response.Code, response.Header())
	}
}

// errReply is a sentinel error for tests that trigger an error reply.
var errReply = &httpError{code: http.StatusInternalServerError}
