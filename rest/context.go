package rest

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"time"
)

// A Context holds the state of an HTTP request and response.
// Engine initializes and recycles it for each request; its zero value is not usable.
// It must not be accessed concurrently or retained after the request ends.
// It implements http.ResponseWriter, http.Flusher, and io.StringWriter.
//
//	c.Header().Set("Cache-Control", "no-store")
//	return c.JSON(c.Req.Param("id"))
type Context struct {
	Req  Request
	Resp Response

	probe   probe
	cancels []context.CancelFunc
	values  map[string]any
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

// Get returns the value stored under key, or nil if absent.
//
//	user, ok := c.Get("user").(*User)
func (c *Context) Get(key string) any {
	return c.values[key]
}

// Timeout derives the request context with a deadline for the rest of the
// request. The derived context stays alive through response production and is
// canceled when the request releases its resources. A non-positive duration
// leaves the current deadline unchanged.
//
//	c.Timeout(5 * time.Second)
func (c *Context) Timeout(timeout time.Duration) {
	if timeout <= 0 {
		return
	}

	ctx, cancel := context.WithTimeout(c.Req.Context(), timeout)
	c.Req.SetContext(ctx)
	c.cancels = append(c.cancels, cancel)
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

// JSON encodes v as JSON and declares the response.
// Return the result directly without testing it for nil.
//
//	return c.JSON(user).Status(http.StatusCreated)
func (c *Context) JSON(v any) *reply {
	data, err := json.Marshal(v)
	if err != nil {
		return &reply{err: err}
	}

	return c.Resp.set(responseData{status: http.StatusOK, contentType: "application/json", body: data})
}

// XML encodes v as XML and declares the response.
//
//	return c.XML(data)
func (c *Context) XML(v any) *reply {
	data, err := xml.Marshal(v)
	if err != nil {
		return &reply{err: err}
	}

	return c.Resp.set(responseData{status: http.StatusOK, contentType: "application/xml; charset=utf-8", body: data})
}

// Text declares a plain text response.
//
//	return c.Text("ok")
func (c *Context) Text(s string) *reply {
	return c.Resp.set(responseData{
		status:      http.StatusOK,
		contentType: "text/plain; charset=utf-8",
		text:        s,
	})
}

// HTML declares an HTML response.
//
//	return c.HTML(page)
func (c *Context) HTML(s string) *reply {
	return c.Resp.set(responseData{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		text:        s,
	})
}

// Blob declares a binary response with the given content type.
// An empty contentType is detected from data.
//
//	return c.Blob(data, "image/png")
func (c *Context) Blob(data []byte, contentType string) *reply {
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	return c.Resp.set(responseData{status: http.StatusOK, contentType: contentType, body: data})
}

// NoContent declares an empty 204 response.
//
//	return c.NoContent()
func (c *Context) NoContent() *reply {
	return c.Resp.set(responseData{status: http.StatusNoContent})
}

// Redirect declares a redirect with a default status of 302.
//
//	return c.Redirect("/login")
func (c *Context) Redirect(location string) *reply {
	return c.Resp.set(responseData{status: http.StatusFound, location: location})
}

// Stream streams reader when the response is written.
// An empty contentType defaults to "application/octet-stream".
//
//	return c.Stream(reader, "video/mp4")
func (c *Context) Stream(reader io.Reader, contentType string) *reply {
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return c.Resp.set(responseData{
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
	return c.Resp.set(responseData{
		status: http.StatusOK,
		produce: func(c *Context) error {
			return unwrapReply(send(c))
		},
	})
}

// Download serves a file from files as an attachment after middleware returns.
//
//	return c.Download(reports, "latest.pdf", "report.pdf")
func (c *Context) Download(files fs.FS, name, filename string) *reply {
	return c.Resp.set(responseData{
		status:      http.StatusOK,
		isFile:      true,
		files:       files,
		file:        name,
		disposition: mime.FormatMediaType("attachment", map[string]string{"filename": filename}),
	})
}

// File defers serving name from files so headers and cookies can be set before commitment.
//
//	return c.File(assets, "avatar.png").Header("Cache-Control", "no-cache")
func (c *Context) File(files fs.FS, name string) *reply {
	return c.Resp.set(responseData{status: http.StatusOK, isFile: true, files: files, file: name})
}
