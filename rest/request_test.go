package rest

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequestTracksContextReplacement(t *testing.T) {
	type key struct{}

	options := testOptions()
	options.Middleware = func(chain *Chain) {
		chain.Append(func(c *Context, next Handler) error {
			c.Req.WithContext(context.WithValue(c.Req.Context(), key{}, "user"))

			return next(c)
		})
	}

	router := New(options)
	router.Get("/", func(c *Context) error {
		if c.Req.Context() != c.Req.Request.Context() || c.Req.Context().Value(key{}) != "user" {
			t.Fatal("standard context was not propagated")
		}

		return c.Text("ok")
	})

	if response := perform(router, "GET", "/", "", ""); response.Code != 200 {
		t.Fatal(response.Code)
	}
}

func TestClientIP(t *testing.T) {
	for _, test := range []struct {
		name    string
		options Options
		remote  string
		want    string
	}{
		{
			"default from RemoteAddr",
			testOptions(),
			net.JoinHostPort("10.0.0.1", "1234"),
			"10.0.0.1",
		},
		{
			"resolver overrides",
			Options{IPResolver: func(*http.Request) string { return "resolved" }, Logger: testOptions().Logger},
			"",
			"resolved",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := New(test.options)
			app.Get("/ip", func(c *Context) error { return c.Text(c.Req.ClientIP()) })

			request := httptest.NewRequest("GET", "/ip", nil)
			request.RemoteAddr = test.remote

			response := httptest.NewRecorder()
			app.ServeHTTP(response, request)

			if response.Body.String() != test.want {
				t.Fatalf("ip: got %q want %q", response.Body.String(), test.want)
			}
		})
	}
}

func TestRequestAccessors(t *testing.T) {
	app := kernelTestApp()
	app.Get("/users/{id}", func(c *Context) error {
		return c.
			Header("X-Method", c.Req.Method()).
			Header("X-Path", c.Req.Path()).
			Header("X-Host", c.Req.Host()).
			Header("X-Scheme", c.Req.Scheme()).
			Header("X-Param", c.Req.Param("id")).
			Header("X-Query", c.Req.Query("q")).
			Header("X-Header", c.Req.Header("X-Test")).
			NoContent()
	})

	request := httptest.NewRequest("GET", "http://example.com/users/42?q=hi", nil)
	request.Header.Set("X-Test", "hdr")

	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)

	for header, want := range map[string]string{
		"X-Method": "GET",
		"X-Path":   "/users/42",
		"X-Host":   "example.com",
		"X-Scheme": "http",
		"X-Param":  "42",
		"X-Query":  "hi",
		"X-Header": "hdr",
	} {
		if got := response.Header().Get(header); got != want {
			t.Fatalf("%s: got %q want %q", header, got, want)
		}
	}
}
