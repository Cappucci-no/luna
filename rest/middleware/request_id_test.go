package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

type requestIDUnrelatedKey struct{}

func TestRequestID(t *testing.T) {
	longID := strings.Repeat("a", 128)

	tests := []struct {
		name       string
		incoming   string
		omitHeader bool
		wantID     string
		wantNew    bool
	}{
		{
			name:       "generates when header is absent",
			omitHeader: true,
			wantNew:    true,
		},
		{
			name:    "generates when header is empty",
			wantNew: true,
		},
		{
			name:     "preserves simple id",
			incoming: "request-7",
			wantID:   "request-7",
		},
		{
			name:     "preserves allowed punctuation",
			incoming: "AZaz09-_.:token",
			wantID:   "AZaz09-_.:token",
		},
		{
			name:     "preserves single character id",
			incoming: "x",
			wantID:   "x",
		},
		{
			name:     "preserves id at maximum length",
			incoming: longID,
			wantID:   longID,
		},
		{
			name:     "replaces id over maximum length",
			incoming: longID + "a",
			wantNew:  true,
		},
		{
			name:     "replaces id containing space",
			incoming: "bad id",
			wantNew:  true,
		},
		{
			name:     "replaces id containing slash",
			incoming: "bad/id",
			wantNew:  true,
		},
		{
			name:     "replaces id containing at sign",
			incoming: "bad@id",
			wantNew:  true,
		},
		{
			name:     "replaces id containing non-ascii",
			incoming: "bad-id-é",
			wantNew:  true,
		},
		{
			name:     "replaces id containing control character",
			incoming: "bad\nid",
			wantNew:  true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var gotContext, gotHeader string
			engine := rest.New(rest.Options{Middleware: []rest.Middleware{middleware.RequestID()}})
			engine.Get("/", func(c *rest.Context) error {
				gotContext = middleware.RequestIDFrom(c.Req.Context())
				gotHeader = c.Header().Get(middleware.RequestIDHeader)
				return c.Text(gotContext)
			})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if !test.omitHeader {
				req.Header.Set(middleware.RequestIDHeader, test.incoming)
			}
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			require.Equal(t, http.StatusOK, resp.Code)
			got := resp.Body.String()
			if test.wantNew {
				assert.Regexp(t, `^[0-9a-f]{32}$`, got)
				assert.NotEqual(t, test.incoming, got)
			} else {
				assert.Equal(t, test.wantID, got)
			}
			assert.Equal(t, got, gotContext)
			assert.Equal(t, got, gotHeader)
			assert.Equal(t, got, resp.Header().Get(middleware.RequestIDHeader))
			assert.Equal(t, "X-Request-Id", middleware.RequestIDHeader)
		})
	}
}

func TestRequestIDGeneratesUniqueIDs(t *testing.T) {
	const count = 64

	engine := rest.New(rest.Options{Middleware: []rest.Middleware{middleware.RequestID()}})
	engine.Get("/", func(c *rest.Context) error {
		return c.Text(middleware.RequestIDFrom(c.Req.Context()))
	})

	seen := make(map[string]struct{}, count)
	for range count {
		resp := httptest.NewRecorder()
		engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))

		id := resp.Body.String()
		assert.Regexp(t, `^[0-9a-f]{32}$`, id)
		_, duplicate := seen[id]
		assert.False(t, duplicate, "duplicate request id %q", id)
		seen[id] = struct{}{}
		assert.Equal(t, id, resp.Header().Get(middleware.RequestIDHeader))
	}
	assert.Len(t, seen, count)
}

func TestRequestIDFrom(t *testing.T) {
	tests := []struct {
		name string
		ctx  context.Context
		want string
	}{
		{
			name: "background context has no id",
			ctx:  context.Background(),
			want: "",
		},
		{
			name: "unrelated string key is ignored",
			ctx:  context.WithValue(context.Background(), "request_id", "forged"),
			want: "",
		},
		{
			name: "unrelated typed key is ignored",
			ctx:  context.WithValue(context.Background(), requestIDUnrelatedKey{}, "forged"),
			want: "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, middleware.RequestIDFrom(test.ctx))
		})
	}
}

func TestRequestIDWithoutMiddleware(t *testing.T) {
	engine := rest.New()
	engine.Get("/", func(c *rest.Context) error {
		return c.Text(middleware.RequestIDFrom(c.Req.Context()))
	})

	resp := httptest.NewRecorder()
	engine.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "", resp.Body.String())
	assert.Empty(t, resp.Header().Get(middleware.RequestIDHeader))
}
