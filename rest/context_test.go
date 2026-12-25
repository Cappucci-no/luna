package rest_test

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
)

var (
	_ http.ResponseWriter = (*rest.Context)(nil)
	_ http.Flusher        = (*rest.Context)(nil)
	_ io.StringWriter     = (*rest.Context)(nil)
)

func TestContextRoute(t *testing.T) {
	render := func(c *rest.Context) error { return c.Text(c.Route()) }
	tests := []struct {
		name       string
		method     string
		target     string
		routes     func(*rest.Router)
		wantRoute  string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "matched route",
			method:     http.MethodGet,
			target:     "/users/7",
			routes:     func(r *rest.Router) { r.Get("/users/{id}", render) },
			wantRoute:  "/users/{id}",
			wantStatus: http.StatusOK,
			wantBody:   "/users/{id}",
		},
		{
			name:   "prefixed route",
			method: http.MethodGet,
			target: "/api/users/7",
			routes: func(r *rest.Router) {
				r.Prefix("/api").Get("/users/{id}", render)
			},
			wantRoute:  "/api/users/{id}",
			wantStatus: http.StatusOK,
			wantBody:   "/api/users/{id}",
		},
		{
			name:       "unmatched route",
			method:     http.MethodGet,
			target:     "/missing",
			routes:     func(r *rest.Router) { r.Get("/users/{id}", render) },
			wantRoute:  "",
			wantStatus: http.StatusNotFound,
			wantBody:   `{"message":"Not Found"}`,
		},
		{
			name:       "method mismatch",
			method:     http.MethodPost,
			target:     "/users/7",
			routes:     func(r *rest.Router) { r.Get("/users/{id}", render) },
			wantRoute:  "",
			wantStatus: http.StatusMethodNotAllowed,
			wantBody:   `{"message":"Method Not Allowed"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var gotRoute string
			engine := newEngine(testOptions{
				Middleware: func(chain *[]rest.Middleware) {
					*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
						err := next(c)
						gotRoute = c.Route()
						return err
					})
				},
				Routes: test.routes,
			})

			resp := serve(engine, test.method, test.target, "", "")
			assert.Equal(t, test.wantRoute, gotRoute)
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}

func TestContextTimeout(t *testing.T) {
	tests := []struct {
		name           string
		timeout        time.Duration
		parentDeadline bool
		requests       int
		wantDeadline   bool
		wantCanceled   bool
	}{
		{
			name:         "positive timeout releases derived context",
			timeout:      time.Minute,
			requests:     2,
			wantDeadline: true,
			wantCanceled: true,
		},
		{
			name:     "zero timeout leaves context unchanged",
			timeout:  0,
			requests: 1,
		},
		{
			name:     "negative timeout leaves context unchanged",
			timeout:  -time.Second,
			requests: 1,
		},
		{
			name:           "zero timeout preserves existing deadline",
			timeout:        0,
			parentDeadline: true,
			requests:       1,
			wantDeadline:   true,
		},
		{
			name:           "negative timeout preserves existing deadline",
			timeout:        -time.Second,
			parentDeadline: true,
			requests:       1,
			wantDeadline:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var contexts []context.Context
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					before := c.Req.Context()
					beforeDeadline, beforeHasDeadline := before.Deadline()

					c.Timeout(test.timeout)
					ctx := c.Req.Context()
					gotDeadline, gotHasDeadline := ctx.Deadline()
					contexts = append(contexts, ctx)

					assert.Equal(t, test.wantDeadline, gotHasDeadline)
					if test.timeout > 0 {
						assert.False(t, beforeHasDeadline)
						assert.WithinDuration(t, time.Now().Add(test.timeout), gotDeadline, time.Second)
					} else if test.parentDeadline {
						assert.True(t, beforeHasDeadline)
						assert.True(t, gotDeadline.Equal(beforeDeadline))
					} else {
						assert.False(t, beforeHasDeadline)
						assert.False(t, gotHasDeadline)
					}

					return c.Text("ok")
				})
			}})

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if test.parentDeadline {
				parent, cancel := context.WithTimeout(context.Background(), time.Hour)
				defer cancel()
				req = req.WithContext(parent)
			}

			for range test.requests {
				resp := pass(t, engine, req)
				require.Equal(t, http.StatusOK, resp.Code)
				assert.Equal(t, "ok", resp.Body.String())
			}

			require.Len(t, contexts, test.requests)
			for _, ctx := range contexts {
				if test.wantCanceled {
					assert.ErrorIs(t, ctx.Err(), context.Canceled)
				} else {
					assert.NoError(t, ctx.Err())
				}
			}
		})
	}
}

func TestContextReplies(t *testing.T) {
	tests := []struct {
		name         string
		handle       rest.Handler
		wantStatus   int
		wantType     string
		wantBody     string
		wantLocation string
	}{
		{
			name:       "json",
			handle:     func(c *rest.Context) error { return c.JSON(map[string]int{"id": 1}) },
			wantStatus: http.StatusOK,
			wantType:   "application/json",
			wantBody:   `{"id":1}`,
		},
		{
			name: "json with explicit status",
			handle: func(c *rest.Context) error {
				return c.JSON(map[string]int{"id": 1}).Status(http.StatusCreated)
			},
			wantStatus: http.StatusCreated,
			wantType:   "application/json",
			wantBody:   `{"id":1}`,
		},
		{
			name: "xml",
			handle: func(c *rest.Context) error {
				return c.XML(struct {
					XMLName xml.Name `xml:"user"`
					ID      int      `xml:"id"`
				}{ID: 7})
			},
			wantStatus: http.StatusOK,
			wantType:   "application/xml; charset=utf-8",
			wantBody:   "<user><id>7</id></user>",
		},
		{
			name: "json marshal error",
			handle: func(c *rest.Context) error {
				return c.JSON(make(chan int))
			},
			wantStatus: http.StatusInternalServerError,
			wantType:   "application/json",
			wantBody:   `{"message":"Internal Server Error"}`,
		},
		{
			name: "xml marshal error",
			handle: func(c *rest.Context) error {
				return c.XML(make(chan int))
			},
			wantStatus: http.StatusInternalServerError,
			wantType:   "application/json",
			wantBody:   `{"message":"Internal Server Error"}`,
		},
		{
			name:       "text",
			handle:     func(c *rest.Context) error { return c.Text("hello") },
			wantStatus: http.StatusOK,
			wantType:   "text/plain; charset=utf-8",
			wantBody:   "hello",
		},
		{
			name:       "html",
			handle:     func(c *rest.Context) error { return c.HTML("<b>hi</b>") },
			wantStatus: http.StatusOK,
			wantType:   "text/html; charset=utf-8",
			wantBody:   "<b>hi</b>",
		},
		{
			name:       "blob with explicit content type",
			handle:     func(c *rest.Context) error { return c.Blob([]byte("binary\x00data"), "application/octet-stream") },
			wantStatus: http.StatusOK,
			wantType:   "application/octet-stream",
			wantBody:   "binary\x00data",
		},
		{
			name:       "blob detected content type",
			handle:     func(c *rest.Context) error { return c.Blob([]byte("plain text"), "") },
			wantStatus: http.StatusOK,
			wantType:   "text/plain; charset=utf-8",
			wantBody:   "plain text",
		},
		{
			name:       "no content",
			handle:     func(c *rest.Context) error { return c.NoContent() },
			wantStatus: http.StatusNoContent,
		},
		{
			name:         "redirect",
			handle:       func(c *rest.Context) error { return c.Redirect("/login") },
			wantStatus:   http.StatusFound,
			wantLocation: "/login",
		},
		{
			name:       "stream with explicit content type",
			handle:     func(c *rest.Context) error { return c.Stream(strings.NewReader("streamed"), "video/mp4") },
			wantStatus: http.StatusOK,
			wantType:   "video/mp4",
			wantBody:   "streamed",
		},
		{
			name:       "stream with default content type",
			handle:     func(c *rest.Context) error { return c.Stream(strings.NewReader("streamed"), "") },
			wantStatus: http.StatusOK,
			wantType:   "application/octet-stream",
			wantBody:   "streamed",
		},
		{
			name: "stream reader error",
			handle: func(c *rest.Context) error {
				return c.Stream(iotest.ErrReader(errors.New("reader failed")), "")
			},
			wantStatus: http.StatusInternalServerError,
			wantType:   "application/json",
			wantBody:   `{"message":"Internal Server Error"}`,
		},
		{
			name: "stream func writes through context",
			handle: func(c *rest.Context) error {
				return c.StreamFunc(func(c *rest.Context) error {
					_, err := c.WriteString("sent")
					return err
				})
			},
			wantStatus: http.StatusOK,
			wantBody:   "sent",
		},
		{
			name: "stream func error",
			handle: func(c *rest.Context) error {
				return c.StreamFunc(func(*rest.Context) error {
					return errors.New("send failed")
				})
			},
			wantStatus: http.StatusInternalServerError,
			wantType:   "application/json",
			wantBody:   `{"message":"Internal Server Error"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", test.handle)
			}})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantType, resp.Header().Get("Content-Type"))
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantLocation, resp.Header().Get("Location"))
		})
	}
}

func TestContextFileServesFS(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "greeting.txt"), []byte("hello from disk"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "report.txt"), []byte("report from disk"), 0o600))

	files := fstest.MapFS{
		"greeting.txt": &fstest.MapFile{Data: []byte("hello from fs")},
		"report.txt":   &fstest.MapFile{Data: []byte("report")},
	}
	tests := []struct {
		name        string
		files       fs.FS
		file        string
		contentType string
		wantStatus  int
		wantType    string
		wantBody    string
	}{
		{
			name:       "explicit filesystem",
			files:      files,
			file:       "greeting.txt",
			wantStatus: http.StatusOK,
			wantBody:   "hello from fs",
		},
		{
			name:       "os directory filesystem",
			files:      os.DirFS(dir),
			file:       "greeting.txt",
			wantStatus: http.StatusOK,
			wantBody:   "hello from disk",
		},
		{
			name:        "header content type",
			files:       files,
			file:        "greeting.txt",
			contentType: "application/x-luna",
			wantStatus:  http.StatusOK,
			wantType:    "application/x-luna",
			wantBody:    "hello from fs",
		},
		{
			name:       "missing file",
			files:      files,
			file:       "missing.txt",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					if test.contentType != "" {
						return c.File(test.files, test.file).
							Header("Cache-Control", "no-store").
							Header("Content-Type", test.contentType)
					}
					return c.File(test.files, test.file).Header("Cache-Control", "no-store")
				})
			}})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantBody != "" {
				assert.Equal(t, test.wantBody, resp.Body.String())
			}
			if test.wantStatus == http.StatusOK {
				assert.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
			}
			if test.wantType != "" {
				assert.Equal(t, test.wantType, resp.Header().Get("Content-Type"))
			}
		})
	}
}

func TestContextDownloadServesFS(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "report.txt"), []byte("report from disk"), 0o600))

	files := fstest.MapFS{
		"report.txt": &fstest.MapFile{Data: []byte("report")},
	}
	tests := []struct {
		name       string
		files      fs.FS
		file       string
		filename   string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "explicit filesystem",
			files:      files,
			file:       "report.txt",
			filename:   "report.txt",
			wantStatus: http.StatusOK,
			wantBody:   "report",
		},
		{
			name:       "unicode filename",
			files:      files,
			file:       "report.txt",
			filename:   "年度报告.txt",
			wantStatus: http.StatusOK,
			wantBody:   "report",
		},
		{
			name:       "os directory filesystem",
			files:      os.DirFS(dir),
			file:       "report.txt",
			filename:   "report.txt",
			wantStatus: http.StatusOK,
			wantBody:   "report from disk",
		},
		{
			name:       "missing file",
			files:      files,
			file:       "missing.txt",
			filename:   "missing.txt",
			wantStatus: http.StatusNotFound,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					return c.Download(test.files, test.file, test.filename).Header("Cache-Control", "no-store")
				})
			}})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			if test.wantBody != "" {
				assert.Equal(t, test.wantBody, resp.Body.String())
				assert.Equal(t, "no-store", resp.Header().Get("Cache-Control"))
			}
			if test.wantStatus != http.StatusOK {
				return
			}

			mediaType, params, err := mime.ParseMediaType(resp.Header().Get("Content-Disposition"))
			require.NoError(t, err)
			assert.Equal(t, "attachment", mediaType)
			assert.Equal(t, test.filename, params["filename"])
		})
	}
}

func TestContextImplementsResponseWriterAndSeparatesRequestHeaders(t *testing.T) {
	tests := []struct {
		name       string
		handle     rest.Handler
		wantStatus int
		wantBody   string
	}{
		{
			name: "direct response writer",
			handle: func(c *rest.Context) error {
				var w http.ResponseWriter = c
				w.Header().Set("X-Source", "response")
				w.Header().Set("X-Response-Only", "response-only")
				w.WriteHeader(http.StatusCreated)
				_, err := w.Write([]byte(c.Req.Header("X-Source")))
				return err
			},
			wantStatus: http.StatusCreated,
			wantBody:   "request",
		},
		{
			name: "declared reply",
			handle: func(c *rest.Context) error {
				c.Header().Set("X-Source", "response")
				c.Header().Set("X-Response-Only", "response-only")
				return c.Text(c.Req.Header("X-Source")).Status(http.StatusCreated)
			},
			wantStatus: http.StatusCreated,
			wantBody:   "request",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", test.handle)
			}})
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Header.Set("X-Source", "request")
			req.Header.Set("X-Request-Only", "request-only")

			resp := pass(t, engine, req)
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, "response", resp.Header().Get("X-Source"))
			assert.Equal(t, "response-only", resp.Header().Get("X-Response-Only"))
			assert.Empty(t, resp.Header().Get("X-Request-Only"))

			assert.Equal(t, "request", req.Header.Get("X-Source"))
			assert.Equal(t, "request-only", req.Header.Get("X-Request-Only"))
			assert.Empty(t, req.Header.Get("X-Response-Only"))
		})
	}
}

func TestContextValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value any
	}{
		{name: "int value", key: "auth.user", value: 42},
		{name: "string value", key: "name", value: "before"},
		{name: "struct value", key: "metadata", value: struct{ ID int }{ID: 7}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got any
			engine := newEngine(testOptions{
				Middleware: func(chain *[]rest.Middleware) {
					*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
						assert.Nil(t, c.Get(test.key))
						c.Set(test.key, test.value)
						err := next(c)
						got = c.Get(test.key)
						return err
					})
				},
				Routes: func(r *rest.Router) {
					r.Get("/", func(c *rest.Context) error {
						assert.Equal(t, test.value, c.Get(test.key))
						assert.Nil(t, c.Req.Context().Value(test.key))
						c.Set(test.key, "after")
						return c.Text("ok")
					})
				},
			})

			for range 3 {
				resp := pass(t, engine, httptest.NewRequest(http.MethodGet, "/", nil))
				require.Equal(t, http.StatusOK, resp.Code)
				require.Equal(t, "ok", resp.Body.String())
				assert.Equal(t, "after", got)
				got = nil
			}
		})
	}
}

func BenchmarkContextValues(b *testing.B) {
	tests := []struct {
		name   string
		handle rest.Handler
	}{
		{"Baseline", func(c *rest.Context) error { return c.Text("Luna") }},
		{"SetGet", func(c *rest.Context) error {
			c.Set("name", "Luna")
			return c.Text(c.Get("name").(string))
		}},
	}

	for _, test := range tests {
		b.Run(test.name, func(b *testing.B) {
			engine := newEngine(testOptions{Routes: func(r *rest.Router) {
				r.Get("/", test.handle)
			}})
			req := benchmarkRequest(http.MethodGet, "/")
			w := httptest.NewRecorder()
			b.ReportAllocs()
			for b.Loop() {
				w.Body.Reset()
				engine.ServeHTTP(w, req)
			}
		})
	}
}
