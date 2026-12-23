package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"sync"
)

var contexts = sync.Pool{New: func() any { return new(Context) }}

// A Context holds the state of an HTTP request and response.
// The kernel initializes it for each request. Its zero value is not usable.
// It must not be accessed concurrently or retained after the request ends.
// Context implements http.ResponseWriter and http.Flusher directly.
//
//	c.Header().Set("Cache-Control", "no-store")
//	return c.JSON(c.Req.Param("id"))
type Context struct {
	Req      Request
	response response

	kernel *Kernel
	probe  probe
	cancel context.CancelFunc
	values map[string]any
}

// Views renders named templates through Context.Render.
type Views interface {
	Render(context.Context, io.Writer, string, any) error
}

// Set stores a value for this request only.
// Values are local to Context and are not added to c.Req.Context().
//
//	c.Set("user", user)
func (c *Context) Set(key string, value any) {
	if c.values == nil {
		c.values = make(map[string]any)
	}
	c.values[key] = value
}

// Get returns the value stored under key or nil if absent.
//
//	user, ok := c.Get("user").(*User)
func (c *Context) Get(key string) any {
	return c.values[key]
}

// Route returns the matched route pattern, or "" when no route matched.
//
//	route := c.Route()
func (c *Context) Route() string {
	if c.probe.matched == nil {
		return ""
	}

	return c.probe.matched.route.path
}

// Logger returns the logger configured on the request's kernel.
//
//	logger := c.Logger()
func (c *Context) Logger() *slog.Logger {
	return c.kernel.logger()
}

// JSON encodes a JSON response. Return the result directly without testing it for nil.
//
//	return c.JSON(user).Status(http.StatusCreated)
func (c *Context) JSON(v any) *reply {
	data, err := json.Marshal(v)
	if err != nil {
		return &reply{err: err}
	}

	return c.response.set(responseData{status: http.StatusOK, contentType: "application/json", body: data})
}

// XML encodes an XML response.
//
//	return c.XML(data)
func (c *Context) XML(v any) *reply {
	data, err := xml.Marshal(v)
	if err != nil {
		return &reply{err: err}
	}

	return c.response.set(responseData{status: http.StatusOK, contentType: "application/xml; charset=utf-8", body: data})
}

// Text declares a plain text response.
//
//	return c.Text("ok")
func (c *Context) Text(s string) *reply {
	return c.response.set(responseData{
		status:      http.StatusOK,
		contentType: "text/plain; charset=utf-8",
		text:        s,
	})
}

// HTML declares an HTML response.
//
//	return c.HTML(page)
func (c *Context) HTML(s string) *reply {
	return c.response.set(responseData{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		text:        s,
	})
}

// Blob declares a binary response.
//
//	return c.Blob(data, "image/png")
func (c *Context) Blob(data []byte, contentType string) *reply {
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	return c.response.set(responseData{status: http.StatusOK, contentType: contentType, body: data})
}

// NoContent declares an empty 204 response.
//
//	return c.NoContent()
func (c *Context) NoContent() *reply {
	return c.response.set(responseData{status: http.StatusNoContent})
}

// Redirect declares a redirect with a default status of 302.
//
//	return c.Redirect("/login")
func (c *Context) Redirect(location string) *reply {
	return c.response.set(responseData{status: http.StatusFound, location: location})
}

// Render defers template rendering until response commitment.
//
//	return c.Render("home", data)
func (c *Context) Render(name string, data any) *reply {
	return c.response.set(responseData{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		produce: func(c *Context) error {
			return renderTemplate(c, name, data)
		},
	})
}

func renderTemplate(c *Context, name string, data any) error {
	if c.kernel.Views == nil {
		return errors.New("rest: renderer is not configured")
	}

	var buf bytes.Buffer
	if err := c.kernel.Views.Render(c.Req.Context(), &buf, name, data); err != nil {
		return err
	}

	_, err := c.Write(buf.Bytes())

	return err
}

// Stream streams a reader when the response is written.
//
//	return c.Stream(reader, "video/mp4")
func (c *Context) Stream(reader io.Reader, contentType string) *reply {
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return c.response.set(responseData{
		status:      http.StatusOK,
		contentType: contentType,
		produce: func(c *Context) error {
			_, err := io.Copy(c, reader)

			return err
		},
	})
}

// StreamFunc calls send when the response is written.
//
//	return c.StreamFunc(send)
func (c *Context) StreamFunc(send func(*Context) error) *reply {
	return c.response.set(responseData{
		status: http.StatusOK,
		produce: func(c *Context) error {
			return unwrapReply(send(c))
		},
	})
}

// Download serves a file as an attachment after middleware returns.
//
//	return c.Download("reports/latest.pdf", "report.pdf")
func (c *Context) Download(name, filename string) *reply {
	return c.response.set(responseData{
		status:      http.StatusOK,
		isFile:      true,
		file:        name,
		disposition: mime.FormatMediaType("attachment", map[string]string{"filename": filename}),
	})
}

// File defers file serving so headers and cookies can be set before commitment.
//
//	return c.File("avatar.png").Header("Cache-Control", "no-cache")
func (c *Context) File(name string) *reply {
	return c.response.set(responseData{status: http.StatusOK, isFile: true, file: name})
}

// serveFile lets net/http resolve HEAD, range and conditional requests.
func (c *Context) serveFile(name string) {
	target := &c.response
	if files := c.kernel.Files; files != nil {
		http.ServeFileFS(target, c.Req.raw, files, name)
	} else {
		http.ServeFile(target, c.Req.raw, name)
	}
}

func (c *Context) release() {
	if c.cancel != nil {
		c.cancel()
	}

	if raw := c.Req.raw; raw != nil && raw.MultipartForm != nil {
		_ = raw.MultipartForm.RemoveAll()
		raw.MultipartForm = nil
	}

	c.Req.clearReadDeadline()

	clear(c.values)
	clear(c.probe.header)
	clear(c.response.header)
	header := c.response.header
	*c = Context{
		values:   c.values,
		probe:    probe{header: c.probe.header},
		response: response{header: header},
	}
	contexts.Put(c)
}

func (k *Kernel) acquire(r *http.Request, w http.ResponseWriter, config *Config) *Context {
	c := contexts.Get().(*Context)
	c.Req = Request{
		raw:                       r,
		limits:                    config.Limits,
		multipartMemory:           config.MultipartMemory,
		disallowUnknownJSONFields: config.DisallowUnknownJSONFields,
		proxies:                   k.Proxies,
		bodyTimeout:               config.BodyTimeout,
	}

	if c.Req.bodyTimeout > 0 {
		c.Req.deadlineWriter = w
	}
	header := c.response.header
	if header == nil {
		header = make(http.Header, 8)
	}
	c.response = response{
		ctx:    c,
		writer: w,
		header: header,
		head:   r.Method == http.MethodHead,
	}
	c.kernel = k

	return c
}
