package rest_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

func TestDefaultConfigPinsRequestPolicy(t *testing.T) {
	config := rest.DefaultConfig()

	if config.Timeout != 0 {
		t.Fatalf("Timeout = %v, want a disabled handler deadline by default", config.Timeout)
	}
	if config.BodyTimeout != 60*time.Second {
		t.Fatalf("BodyTimeout = %v, want %v", config.BodyTimeout, 60*time.Second)
	}
	if config.Limits.Body != 8<<20 {
		t.Fatalf("Limits.Body = %d, want %d", config.Limits.Body, int64(8<<20))
	}
	if config.Limits.Uploads != 64<<20 {
		t.Fatalf("Limits.Uploads = %d, want %d", config.Limits.Uploads, int64(64<<20))
	}
	if config.Limits.Fields != 1000 || config.Limits.Files != 20 {
		t.Fatalf("form limits = %d fields, %d files", config.Limits.Fields, config.Limits.Files)
	}
	if config.MultipartMemory != 4<<20 {
		t.Fatalf("MultipartMemory = %d, want %d", config.MultipartMemory, int64(4<<20))
	}
	if !config.DisallowUnknownJSONFields {
		t.Fatal("unknown JSON fields must be rejected by default")
	}
	if config.RequestID || config.AccessLog {
		t.Fatal("request ID and access log must be opt-in")
	}
}

func TestOptionsConfigAppliesBodyLimit(t *testing.T) {
	mux := newMux(rest.Options{
		Config: func(config *rest.Config) { config.Limits.Body = 4 },
	})
	mux.Post("/", jsonName)

	response := serve(serveStandard(t, mux), "POST", "/", "application/json", `{"name":"luna"}`)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusRequestEntityTooLarge, response.Body.String())
	}
}

func jsonName(c *rest.Context) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := c.Req.BindJSONInto(&in); err != nil {
		return err
	}

	return c.Text(in.Name)
}

func TestRouteLimitsOverrideConfig(t *testing.T) {
	mux := newMux(rest.Options{
		Config: func(config *rest.Config) { config.Limits.Body = 1 << 20 },
	})
	mux.Post("/tight", jsonName).Limits(rest.Limits{Body: 4})
	mux.Post("/wide", jsonName)

	handler := serveStandard(t, mux)
	if response := serve(handler, "POST", "/tight", "application/json", `{"name":"luna"}`); response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("tight route = %d, want %d", response.Code, http.StatusRequestEntityTooLarge)
	}
	if response := serve(handler, "POST", "/wide", "application/json", `{"name":"luna"}`); response.Code != http.StatusOK {
		t.Fatalf("wide route = %d, want %d", response.Code, http.StatusOK)
	}
}

func TestRouteLimitsCapFormShape(t *testing.T) {
	uploads := func(count int) string {
		var body strings.Builder
		for i := range count {
			body.WriteString("--luna\r\nContent-Disposition: form-data; name=\"file")
			body.WriteString(string(rune('a' + i)))
			body.WriteString("\"; filename=\"part.txt\"\r\n\r\n0123456789abcdef\r\n")
		}
		body.WriteString("--luna--\r\n")

		return body.String()
	}

	read := func(c *rest.Context) error {
		_, err := c.Req.FormValue("name")

		return err
	}

	for _, test := range []struct {
		name        string
		limits      rest.Limits
		contentType string
		body        string
	}{
		{"fields", rest.Limits{Fields: 1}, "application/x-www-form-urlencoded", "name=luna&age=3"},
		{"files", rest.Limits{Files: 1}, "multipart/form-data; boundary=luna", uploads(2)},
		{"uploads", rest.Limits{Uploads: 4}, "multipart/form-data; boundary=luna", uploads(1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Post("/", read).Limits(test.limits)

			response := serve(serveStandard(t, mux), "POST", "/", test.contentType, test.body)
			if response.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusRequestEntityTooLarge, response.Body.String())
			}
		})
	}
}

func TestRouteTimeoutBoundsHandler(t *testing.T) {
	mux := newMux()
	mux.Get("/slow", func(c *rest.Context) error {
		<-c.Req.Context().Done()

		return c.Req.Context().Err()
	}).Timeout(10 * time.Millisecond)

	response := serve(serveStandard(t, mux), "GET", "/slow", "", "")
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusServiceUnavailable, response.Body.String())
	}
}

func TestRouteTimeoutZeroDisablesDeadline(t *testing.T) {
	mux := newMux(rest.Options{
		Config: func(config *rest.Config) { config.Timeout = time.Millisecond },
	})
	mux.Get("/stream", func(c *rest.Context) error {
		time.Sleep(5 * time.Millisecond)
		if err := c.Req.Context().Err(); err != nil {
			return err
		}

		return c.Text("done")
	}).Timeout(0)

	response := serve(serveStandard(t, mux), "GET", "/stream", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
}

func TestRouteTimeoutContextLivesThroughDeferredResponse(t *testing.T) {
	var (
		requestContext   context.Context
		afterNextErr     error
		responseWriteErr error
	)
	mux := newMux(rest.Options{Middleware: func(chain *rest.Chain) {
		chain.Append(func(c *rest.Context, next rest.Handler) error {
			err := next(c)
			afterNextErr = c.Req.Context().Err()
			return err
		})
	}})
	mux.Get("/", func(c *rest.Context) error {
		requestContext = c.Req.Context()
		return c.StreamFunc(func(r *rest.Response) error {
			responseWriteErr = requestContext.Err()
			_, err := r.WriteString("ok")
			return err
		})
	}).Timeout(time.Second)

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusOK || response.Body.String() != "ok" {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if afterNextErr != nil {
		t.Fatalf("global middleware observed canceled context after next: %v", afterNextErr)
	}
	if responseWriteErr != nil {
		t.Fatalf("deferred response producer observed canceled context: %v", responseWriteErr)
	}
	select {
	case <-requestContext.Done():
	default:
		t.Fatal("route timeout context was not canceled after ServeHTTP returned")
	}
	if err := requestContext.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("context error after ServeHTTP = %v, want %v", err, context.Canceled)
	}
}
