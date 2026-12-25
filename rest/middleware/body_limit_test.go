package middleware_test

import (
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

type bodyLimitPayload struct {
	Name string `json:"name"`
}

func TestBodyLimit(t *testing.T) {
	payload, err := json.Marshal(bodyLimitPayload{Name: "Ada"})
	require.NoError(t, err)

	body := string(payload)
	const tooLargeBody = `{"message":"Request Entity Too Large"}`

	read := func(c *rest.Context) error {
		if _, err := io.ReadAll(c.Req.Body()); err != nil {
			return err
		}

		return c.Text("ok")
	}
	bind := func(c *rest.Context) error {
		var got bodyLimitPayload
		if err := c.Req.BindInto(&got); err != nil {
			return err
		}

		return c.Text(got.Name)
	}

	tests := []struct {
		name        string
		limit       int64
		secondLimit int64
		body        string
		contentType string
		nilBody     bool
		handler     rest.Handler
		wantStatus  int
		wantBody    string
	}{
		{
			name:        "accepts body at exact limit",
			limit:       int64(len(body)),
			body:        body,
			contentType: "application/json",
			handler:     read,
			wantStatus:  http.StatusOK,
			wantBody:    "ok",
		},
		{
			name:        "rejects body one byte over limit",
			limit:       int64(len(body)) - 1,
			body:        body,
			contentType: "application/json",
			handler:     read,
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantBody:    tooLargeBody,
		},
		{
			name:        "accepts body under limit",
			limit:       int64(len(body)) + 1,
			body:        body,
			contentType: "application/json",
			handler:     read,
			wantStatus:  http.StatusOK,
			wantBody:    "ok",
		},
		{
			name:        "accepts single byte at limit of one",
			limit:       1,
			body:        "a",
			contentType: "text/plain",
			handler:     read,
			wantStatus:  http.StatusOK,
			wantBody:    "ok",
		},
		{
			name:        "rejects two bytes at limit of one",
			limit:       1,
			body:        "ab",
			contentType: "text/plain",
			handler:     read,
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantBody:    tooLargeBody,
		},
		{
			name:        "allows empty body",
			limit:       1,
			body:        "",
			contentType: "text/plain",
			handler:     read,
			wantStatus:  http.StatusOK,
			wantBody:    "ok",
		},
		{
			name:       "allows request without body",
			limit:      1,
			nilBody:    true,
			handler:    read,
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
		{
			name:        "binding at exact limit succeeds",
			limit:       int64(len(body)),
			body:        body,
			contentType: "application/json",
			handler:     bind,
			wantStatus:  http.StatusOK,
			wantBody:    "Ada",
		},
		{
			name:        "binding over limit returns 413",
			limit:       int64(len(body)) - 1,
			body:        body,
			contentType: "application/json",
			handler:     bind,
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantBody:    tooLargeBody,
		},
		{
			name:        "unread body larger than limit passes",
			limit:       1,
			body:        strings.Repeat("x", 1024),
			contentType: "text/plain",
			handler:     func(c *rest.Context) error { return c.Text("ok") },
			wantStatus:  http.StatusOK,
			wantBody:    "ok",
		},
		{
			name:        "tightest of stacked limits applies",
			limit:       int64(len(body)) + 1,
			secondLimit: int64(len(body)) - 1,
			body:        body,
			contentType: "application/json",
			handler:     read,
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantBody:    tooLargeBody,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			limits := []rest.Middleware{middleware.BodyLimit(test.limit)}
			if test.secondLimit != 0 {
				limits = append(limits, middleware.BodyLimit(test.secondLimit))
			}
			engine := rest.New(rest.Options{Middleware: limits})
			engine.Post("/", test.handler)

			var reader io.Reader
			if !test.nilBody {
				reader = strings.NewReader(test.body)
			}
			req := httptest.NewRequest(http.MethodPost, "/", reader)
			if test.contentType != "" {
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}

func TestBodyLimitPanics(t *testing.T) {
	tests := []struct {
		name  string
		limit int64
	}{
		{name: "zero", limit: 0},
		{name: "negative", limit: -1},
		{name: "minimum", limit: math.MinInt64},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, "middleware: body limit must be positive", func() {
				_ = middleware.BodyLimit(test.limit)
			})
		})
	}
}

func TestBodyLimitAppliesPerRequest(t *testing.T) {
	engine := rest.New(rest.Options{Middleware: []rest.Middleware{middleware.BodyLimit(4)}})
	engine.Post("/", func(c *rest.Context) error {
		data, err := io.ReadAll(c.Req.Body())
		if err != nil {
			return err
		}

		return c.Text(string(data))
	})

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "first oversized request rejected",
			body:       "12345",
			wantStatus: http.StatusRequestEntityTooLarge,
			wantBody:   `{"message":"Request Entity Too Large"}`,
		},
		{
			name:       "next request within limit accepted",
			body:       "1234",
			wantStatus: http.StatusOK,
			wantBody:   "1234",
		},
		{
			name:       "later oversized request rejected",
			body:       "123456",
			wantStatus: http.StatusRequestEntityTooLarge,
			wantBody:   `{"message":"Request Entity Too Large"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}
