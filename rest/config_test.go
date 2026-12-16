package rest_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

// TestDefaultConfigPinsRequestPolicy pins the defaults a Mux applies when the
// application configures nothing.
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
	if config.AccessLog.Enabled {
		t.Fatal("the access log must be off by default")
	}
}

// TestOptionsConfigAppliesBodyLimit proves Options.Config reaches the handler: a
// body above the limit is rejected before a handler can decode it.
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

// jsonName echoes a bound JSON field, so a limit that blocks the body is visible as
// an error before the handler runs.
func jsonName(c *rest.Context) error {
	var in struct {
		Name string `json:"name"`
	}
	if err := c.Req.BindJSONInto(&in); err != nil {
		return err
	}

	return c.Text(in.Name)
}

// TestRouteLimitsOverrideConfig proves a route tightens one limit without touching
// the rest: the wide route keeps the configured body limit.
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

// TestRouteLimitsCapFormShape proves the form limits answer 413 before a handler
// reads a value beyond the cap.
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

// TestRouteTimeoutBoundsHandler proves the deadline reaches the handler's context
// and that an expired deadline answers 503.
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

// TestRouteTimeoutZeroDisablesDeadline proves a route keeps Config.Timeout out of
// the way, which a streaming reply needs.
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
