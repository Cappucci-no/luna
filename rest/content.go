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

// Views renders named templates through Context.Render.
type Views interface {
	Render(context.Context, io.Writer, string, any) error
}

// Renderer is kept as an alias for the previous template renderer name.
type Renderer = Views

func (r *Response) JSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}

	return r.set(reply{status: http.StatusOK, contentType: "application/json", body: data})
}

func (r *Response) XML(v any) error {
	data, err := xml.Marshal(v)
	if err != nil {
		return err
	}

	return r.set(reply{status: http.StatusOK, contentType: "application/xml; charset=utf-8", body: data})
}

func (r *Response) Text(s string) error {
	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/plain; charset=utf-8",
		text:        s,
	})
}

func (r *Response) HTML(s string) error {
	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		text:        s,
	})
}

func (r *Response) Blob(data []byte, contentType string) error {
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	return r.set(reply{status: http.StatusOK, contentType: contentType, body: data})
}

func (r *Response) NoContent() error {
	return r.set(reply{status: http.StatusNoContent})
}

func (r *Response) Redirect(location string) error {
	return r.set(reply{status: http.StatusFound, location: location})
}

func (r *Response) Render(name string, data any) error {
	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		produce: func(c *Context) error {
			return renderTemplate(c, name, data)
		},
	})
}

func renderTemplate(c *Context, name string, data any) error {
	if c.kernel == nil || c.kernel.Views == nil {
		return errors.New("rest: renderer is not configured")
	}

	var buf bytes.Buffer
	if err := c.kernel.Views.Render(c.Req.Context(), &buf, name, data); err != nil {
		return err
	}

	_, err := c.Response.Write(buf.Bytes())

	return err
}

func (r *Response) Stream(reader io.Reader, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return r.set(reply{
		status:      http.StatusOK,
		contentType: contentType,
		produce: func(c *Context) error {
			_, err := io.Copy(&c.Response, reader)

			return err
		},
	})
}

func (r *Response) StreamFunc(send func(*Response) error) error {
	return r.set(reply{
		status: http.StatusOK,
		produce: func(c *Context) error {
			return send(&c.Response)
		},
	})
}

func (c *Context) Download(name, filename string) error {
	if c.Response.writer.Header().Get("Content-Disposition") == "" {
		c.Response.pending.disposition = mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	}

	return c.File(name)
}

func (c *Context) File(name string) error {
	if c.Committed() {
		return ErrResponseCommitted
	}

	target := c.Response.HTTPWriter()
	if files := c.Files(); files != nil {
		http.ServeFileFS(target, c.Req.raw, files, name)
	} else {
		http.ServeFile(target, c.Req.raw, name)
	}

	if !c.Committed() {
		c.Response.WriteHeader(http.StatusOK)
	}

	return nil
}
