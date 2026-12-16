package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"net/http"
)

// Renderer renders a named template and must support concurrent calls.
type Renderer interface {
	Render(context.Context, io.Writer, string, any) error
}

// JSON sends value encoded as JSON. A bodyless explicit final status keeps the
// media type and skips encoding.
func (r *Response) JSON(v any) error {
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK, contentType: "application/json"})
	}

	data, err := json.Marshal(v)
	if err != nil {
		return err
	}

	return r.set(reply{status: http.StatusOK, contentType: "application/json", body: data})
}

// XML sends value encoded as XML.
func (r *Response) XML(v any) error {
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK, contentType: "application/xml; charset=utf-8"})
	}

	data, err := xml.Marshal(v)
	if err != nil {
		return err
	}

	return r.set(reply{status: http.StatusOK, contentType: "application/xml; charset=utf-8", body: data})
}

// Text sends value as plain UTF-8 text.
func (r *Response) Text(s string) error {
	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/plain; charset=utf-8",
		text:        s,
	})
}

// HTML sends the supplied markup without escaping it.
func (r *Response) HTML(s string) error {
	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		text:        s,
	})
}

// Blob sends data with the given media type. An empty media type is detected from
// the content.
func (r *Response) Blob(data []byte, contentType string) error {
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK, contentType: contentType})
	}
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	return r.set(reply{status: http.StatusOK, contentType: contentType, body: data})
}

// NoContent sends a 204 with no body.
func (r *Response) NoContent() error {
	return r.set(reply{status: http.StatusNoContent})
}

// Redirect sends a 302 with a Location header and an empty body. An explicit
// status set with Status takes precedence.
func (r *Response) Redirect(location string) error {
	return r.set(reply{status: http.StatusFound, location: location})
}

// Render renders a configured template when the reply is sent.
func (r *Response) Render(name string, data any) error {
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK, contentType: "text/html; charset=utf-8"})
	}

	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		produce: func(c *Context) error {
			if c.Response.head {
				return nil
			}

			return renderTemplate(c, name, data)
		},
	})
}

// renderTemplate renders the named template into the response.
func renderTemplate(c *Context, name string, data any) error {
	if c.deps.renderer == nil {
		return errors.New("rest: renderer is not configured")
	}

	var buf bytes.Buffer
	if err := c.deps.renderer.Render(c.Req.Context(), &buf, name, data); err != nil {
		return err
	}

	_, err := c.Response.Write(buf.Bytes())

	return err
}

// Stream copies reader when the reply is sent. The caller owns reader and must
// keep it open until then; it is not closed here.
func (r *Response) Stream(reader io.Reader, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK, contentType: contentType})
	}

	return r.set(reply{
		status:      http.StatusOK,
		contentType: contentType,
		produce: func(c *Context) error {
			if c.Response.head {
				return nil
			}

			_, err := io.Copy(&c.Response, reader)

			return err
		},
	})
}

// StreamFunc runs send when the reply is sent, except for HEAD and statuses that
// forbid a body. send writes through the Response, so commitment and size stay
// accurate.
func (r *Response) StreamFunc(send func(*Response) error) error {
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK})
	}

	return r.set(reply{
		status: http.StatusOK,
		produce: func(c *Context) error {
			if c.Response.head {
				return nil
			}

			return send(&c.Response)
		},
	})
}

// Download serves name as an attachment with the given filename.
func (c *Context) Download(name, filename string) error {
	if c.Response.header["Content-Disposition"] == nil {
		c.Response.pending.disposition = mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	}

	return c.File(name)
}

// FileServer is an optional capability: an Engine serves files through the core
// Response adapter, so conditional requests, ranges and HEAD keep their native
// semantics and commitment stays in Response.
type FileServer interface {
	ServeFile(c *Context, name string) error
}

// File serves name with conditional and range support. The serving Engine must
// implement FileServer; engines that cannot serve files report ErrNotSupported.
func (c *Context) File(name string) error {
	if c.Committed() {
		return ErrResponseCommitted
	}

	server, ok := c.Response.writer.(FileServer)
	if !ok {
		return unsupported("file serving")
	}

	return server.ServeFile(c, name)
}
