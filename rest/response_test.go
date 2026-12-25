package rest_test

import (
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/Cappucci-no/luna/rest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponseReplies(t *testing.T) {
	type payload struct {
		ID int `json:"id" xml:"id"`
	}
	tests := []struct {
		name         string
		handler      rest.Handler
		wantStatus   int
		wantBody     string
		wantType     string
		wantLocation string
	}{
		{
			name:       "json",
			handler:    func(c *rest.Context) error { return c.JSON(payload{ID: 1}) },
			wantStatus: http.StatusOK,
			wantBody:   `{"id":1}`,
			wantType:   "application/json",
		},
		{
			name:       "json created",
			handler:    func(c *rest.Context) error { return c.JSON("created").Status(http.StatusCreated) },
			wantStatus: http.StatusCreated,
			wantBody:   `"created"`,
			wantType:   "application/json",
		},
		{
			name:       "xml",
			handler:    func(c *rest.Context) error { return c.XML(payload{ID: 1}) },
			wantStatus: http.StatusOK,
			wantBody:   `<payload><id>1</id></payload>`,
			wantType:   "application/xml; charset=utf-8",
		},
		{
			name:       "text",
			handler:    func(c *rest.Context) error { return c.Text("hello") },
			wantStatus: http.StatusOK,
			wantBody:   "hello",
			wantType:   "text/plain; charset=utf-8",
		},
		{
			name:       "html",
			handler:    func(c *rest.Context) error { return c.HTML("<b>hi</b>") },
			wantStatus: http.StatusOK,
			wantBody:   "<b>hi</b>",
			wantType:   "text/html; charset=utf-8",
		},
		{
			name:       "blob explicit type",
			handler:    func(c *rest.Context) error { return c.Blob([]byte("data"), "application/octet-stream") },
			wantStatus: http.StatusOK,
			wantBody:   "data",
			wantType:   "application/octet-stream",
		},
		{
			name:       "blob detected type",
			handler:    func(c *rest.Context) error { return c.Blob([]byte("<html></html>"), "") },
			wantStatus: http.StatusOK,
			wantBody:   "<html></html>",
			wantType:   "text/html; charset=utf-8",
		},
		{
			name:       "no content",
			handler:    func(c *rest.Context) error { return c.NoContent() },
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "reset content",
			handler:    func(c *rest.Context) error { return c.Text("omitted").Status(http.StatusResetContent) },
			wantStatus: http.StatusResetContent,
			wantType:   "text/plain; charset=utf-8",
		},
		{
			name:       "not modified",
			handler:    func(c *rest.Context) error { return c.Text("omitted").Status(http.StatusNotModified) },
			wantStatus: http.StatusNotModified,
			wantType:   "text/plain; charset=utf-8",
		},
		{
			name:         "redirect",
			handler:      func(c *rest.Context) error { return c.Redirect("/login") },
			wantStatus:   http.StatusFound,
			wantLocation: "/login",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", test.handler)
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantType, resp.Header().Get("Content-Type"))
			assert.Equal(t, test.wantLocation, resp.Header().Get("Location"))
		})
	}
}

func TestResponseReplyMethods(t *testing.T) {
	tests := []struct {
		name        string
		handler     rest.Handler
		wantStatus  int
		wantHeaders map[string]string
		wantCookies []string
		wantBody    string
	}{
		{
			name: "status header cookie and removal",
			handler: func(c *rest.Context) error {
				return c.JSON(map[string]int{"id": 1}).
					Status(http.StatusCreated).
					Header("X-Version", "1").
					WithoutHeader("Content-Type").
					Cookie(&http.Cookie{Name: "session", Value: "abc"}).
					Cookie(&http.Cookie{Name: "theme", Value: "dark"})
			},
			wantStatus:  http.StatusCreated,
			wantHeaders: map[string]string{"X-Version": "1", "Content-Type": ""},
			wantCookies: []string{"session=abc", "theme=dark"},
			wantBody:    `{"id":1}`,
		},
		{
			name: "context cookie",
			handler: func(c *rest.Context) error {
				c.Cookie(&http.Cookie{Name: "session", Value: "abc"})
				c.Cookie(&http.Cookie{Name: "theme", Value: "dark"})
				return c.Text("ok")
			},
			wantStatus:  http.StatusOK,
			wantHeaders: map[string]string{"Content-Type": "text/plain; charset=utf-8"},
			wantCookies: []string{"session=abc", "theme=dark"},
			wantBody:    "ok",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", test.handler)
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			for key, want := range test.wantHeaders {
				assert.Equal(t, want, resp.Header().Get(key))
			}
			var cookies []string
			for _, cookie := range resp.Result().Cookies() {
				cookies = append(cookies, cookie.Name+"="+cookie.Value)
			}
			assert.Equal(t, test.wantCookies, cookies)
		})
	}
}

func TestReplyEncodingErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler rest.Handler
	}{
		{
			name: "json",
			handler: func(c *rest.Context) error {
				return c.JSON(make(chan int))
			},
		},
		{
			name: "xml",
			handler: func(c *rest.Context) error {
				return c.XML(make(chan int))
			},
		},
		{
			name: "json marshaler",
			handler: func(c *rest.Context) error {
				return c.JSON(jsonMarshaler{})
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", test.handler)
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, http.StatusInternalServerError, resp.Code)
		})
	}
}

type jsonMarshaler struct{}

func (jsonMarshaler) MarshalJSON() ([]byte, error) {
	return nil, errors.New("encoding failed")
}

func TestReplyErrorAndUnwrap(t *testing.T) {
	tests := []struct {
		name      string
		succeeded bool
	}{
		{name: "successful reply", succeeded: true},
		{name: "failed reply"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", func(c *rest.Context) error {
						value := any(map[string]int{"id": 1})
						if !test.succeeded {
							value = make(chan int)
						}
						reply := c.JSON(value)
						if test.succeeded {
							assert.Equal(t, "", reply.Error())
							assert.NoError(t, reply.Unwrap())
						} else {
							assert.Contains(t, reply.Error(), "json")
							assert.Error(t, reply.Unwrap())
						}
						return c.Text("ok")
					})
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, http.StatusOK, resp.Code)
			assert.Equal(t, "ok", resp.Body.String())
		})
	}
}

func TestResponseWritesAndCommitsOnce(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		writeString bool
		wantStatus  int
		wantBody    string
		wantErr     error
	}{
		{name: "write bytes", status: http.StatusCreated, body: "hello", wantStatus: http.StatusCreated, wantBody: "hello"},
		{name: "write string", status: http.StatusOK, body: "world", writeString: true, wantStatus: http.StatusOK, wantBody: "world"},
		{name: "no content", status: http.StatusNoContent, body: "ignored", wantStatus: http.StatusNoContent, wantErr: http.ErrBodyNotAllowed},
		{name: "reset content", status: http.StatusResetContent, body: "ignored", wantStatus: http.StatusResetContent, wantErr: http.ErrBodyNotAllowed},
		{name: "not modified", status: http.StatusNotModified, body: "ignored", wantStatus: http.StatusNotModified, wantErr: http.ErrBodyNotAllowed},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var written int
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", func(c *rest.Context) error {
						c.Status(test.status)
						c.WriteHeader(test.status)
						c.WriteHeader(http.StatusAccepted)
						var err error
						if test.writeString {
							written, err = c.WriteString(test.body)
						} else {
							written, err = c.Write([]byte(test.body))
						}
						if test.wantErr != nil {
							assert.ErrorIs(t, err, test.wantErr)
						} else {
							assert.NoError(t, err)
							assert.Equal(t, test.status, c.StatusCode())
						}
						assert.True(t, c.Resp.Committed())
						return nil
					})
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			if test.wantErr == nil {
				assert.Equal(t, len(test.wantBody), written)
			}
		})
	}
}

func TestResponseStagesStatusForNextReply(t *testing.T) {
	tests := []struct {
		name       string
		handler    rest.Handler
		wantStatus int
		wantBody   string
		wantType   string
	}{
		{
			name: "status before reply",
			handler: func(c *rest.Context) error {
				return c.Status(http.StatusCreated).JSON(map[string]int{"id": 1})
			},
			wantStatus: http.StatusCreated,
			wantBody:   `{"id":1}`,
			wantType:   "application/json",
		},
		{
			name: "later declaration restores its default status",
			handler: func(c *rest.Context) error {
				c.Status(http.StatusCreated)
				c.JSON(map[string]int{"old": 1})
				return c.Text("new")
			},
			wantStatus: http.StatusOK,
			wantBody:   "new",
			wantType:   "text/plain; charset=utf-8",
		},
		{
			name: "status after reply",
			handler: func(c *rest.Context) error {
				return c.JSON(map[string]int{"id": 1}).Status(http.StatusAccepted)
			},
			wantStatus: http.StatusAccepted,
			wantBody:   `{"id":1}`,
			wantType:   "application/json",
		},
		{
			name: "default status",
			handler: func(c *rest.Context) error {
				return nil
			},
			wantStatus: http.StatusOK,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", test.handler)
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantType, resp.Header().Get("Content-Type"))
		})
	}
}

func TestResponseFlushCommitsPendingReply(t *testing.T) {
	tests := []struct {
		name       string
		flushError bool
	}{
		{name: "flush error"},
		{name: "flush", flushError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", func(c *rest.Context) error {
						c.Text("hello")
						if test.flushError {
							require.NoError(t, c.FlushError())
						} else {
							c.Flush()
						}
						assert.True(t, c.Resp.Committed())
						assert.Equal(t, int64(len("hello")), c.Resp.Size())
						return nil
					})
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.True(t, resp.Flushed)
			assert.Equal(t, "hello", resp.Body.String())
		})
	}
}

func TestResponseGeneratedHeadersAreRetractedOnReplacement(t *testing.T) {
	tests := []struct {
		name        string
		handler     rest.Handler
		wantHeaders map[string]string
		wantBody    string
	}{
		{
			name: "json followed by text",
			handler: func(c *rest.Context) error {
				c.JSON(map[string]int{"old": 1})
				return c.Text("new")
			},
			wantHeaders: map[string]string{
				"Content-Type":        "text/plain; charset=utf-8",
				"Content-Disposition": "",
				"Location":            "",
			},
			wantBody: "new",
		},
		{
			name: "download followed by text",
			handler: func(c *rest.Context) error {
				c.Download(nil, "old.txt", "old.txt")
				return c.Text("new")
			},
			wantHeaders: map[string]string{
				"Content-Type":        "text/plain; charset=utf-8",
				"Content-Disposition": "",
				"Location":            "",
			},
			wantBody: "new",
		},
		{
			name: "redirect followed by text",
			handler: func(c *rest.Context) error {
				c.Redirect("/old")
				return c.Text("new")
			},
			wantHeaders: map[string]string{
				"Content-Type":        "text/plain; charset=utf-8",
				"Content-Disposition": "",
				"Location":            "",
			},
			wantBody: "new",
		},
		{
			name: "changed generated header is preserved",
			handler: func(c *rest.Context) error {
				c.JSON(map[string]int{"old": 1})
				c.Header().Set("Content-Type", "custom/type")
				return c.Text("new")
			},
			wantHeaders: map[string]string{
				"Content-Type":        "custom/type",
				"Content-Disposition": "",
				"Location":            "",
			},
			wantBody: "new",
		},
		{
			name: "explicit default value remains owned",
			handler: func(c *rest.Context) error {
				c.Text("old").Header("Content-Type", "text/plain; charset=utf-8")
				return c.Blob([]byte("new"), "application/octet-stream")
			},
			wantHeaders: map[string]string{
				"Content-Type":        "text/plain; charset=utf-8",
				"Content-Disposition": "",
				"Location":            "",
			},
			wantBody: "new",
		},
		{
			name: "removed generated header stays removed",
			handler: func(c *rest.Context) error {
				c.JSON(map[string]int{"old": 1}).WithoutHeader("Content-Type")
				return c.Text("new")
			},
			wantHeaders: map[string]string{
				"Content-Type":        "text/plain; charset=utf-8",
				"Content-Disposition": "",
				"Location":            "",
			},
			wantBody: "new",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", test.handler)
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, test.wantBody, resp.Body.String())
			for key, want := range test.wantHeaders {
				assert.Equal(t, want, resp.Header().Get(key))
			}
		})
	}
}

func TestResponseRejectsInvalidHeaders(t *testing.T) {
	tests := []struct {
		name   string
		header map[string][]string
	}{
		{name: "transfer encoding", header: map[string][]string{"Transfer-Encoding": {"chunked"}}},
		{name: "trailer", header: map[string][]string{"Trailer": {"X-Trailer"}}},
		{name: "multiple content lengths", header: map[string][]string{"Content-Length": {"1", "2"}}},
		{name: "invalid content length", header: map[string][]string{"Content-Length": {"invalid"}}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", func(c *rest.Context) error {
						for key, values := range test.header {
							c.Header()[key] = values
						}
						return c.Text("hello")
					})
				},
			})

			requirePanic(t, func() { serve(engine, http.MethodGet, "/", "", "") })
		})
	}
}

func TestResponseDiscardsContentLengthWithoutBody(t *testing.T) {
	tests := []struct {
		name   string
		status int
	}{
		{name: "204", status: http.StatusNoContent},
		{name: "205", status: http.StatusResetContent},
		{name: "304", status: http.StatusNotModified},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Routes: func(r *rest.Router) {
					r.Get("/", func(c *rest.Context) error {
						c.Header().Set("Content-Length", "10")
						return c.Text("").Status(test.status)
					})
				},
			})

			resp := serve(engine, http.MethodGet, "/", "", "")

			assert.Equal(t, test.status, resp.Code)
			assert.Equal(t, "", resp.Header().Get("Content-Length"))
		})
	}
}

func TestResponseRejectsInvalidStatus(t *testing.T) {
	tests := []struct {
		name   string
		status int
	}{
		{name: "below 200", status: 199},
		{name: "above 599", status: 600},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requirePanic(t, func() {
				engine := newEngine(testOptions{
					Routes: func(r *rest.Router) {
						r.Get("/", func(c *rest.Context) error {
							return c.Text("hello").Status(test.status)
						})
					},
				})
				serve(engine, http.MethodGet, "/", "", "")
			})
		})
	}
}

func TestResponsePreservesHeaderMapAcrossCommit(t *testing.T) {
	var before, after http.Header
	engine := newEngine(testOptions{
		Routes: func(r *rest.Router) {
			r.Get("/", func(c *rest.Context) error {
				before = c.Header()
				c.WriteHeader(http.StatusCreated)
				after = c.Header()
				c.Header().Set("X-Late", "visible")
				return nil
			})
		},
	})

	resp := serve(engine, http.MethodGet, "/", "", "")

	assert.Equal(t, http.StatusCreated, resp.Code)
	assert.True(t, reflect.ValueOf(before).Pointer() == reflect.ValueOf(after).Pointer())
	assert.Equal(t, "visible", resp.Header().Get("X-Late"))
}
