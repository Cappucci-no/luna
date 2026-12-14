package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
)

// Renderer renders a named template and must support concurrent calls.
type Renderer interface {
	Render(context.Context, io.Writer, string, any) error
}

// reply is the replaceable declaration of a response: its status, framework
// metadata, body and deferred producer. The Mux replaces the whole reply when a
// handler fails, so an error handler starts from a clean declaration while the
// Response lifetime (writer, explicit headers, finalizers) is untouched.
//
// contentType, location and disposition are framework-generated fields; they
// belong to the current declaration and are dropped when it is replaced.
// Explicit headers live on Response and survive.
type reply struct {
	status      int
	contentType string
	location    string
	disposition string
	body        []byte
	stream      func(*Context) error
}

// Response is the pending reply for one request. Its lifetime is never replaced;
// only the reply declaration is. Context embeds it and manages the request
// lifecycle.
type Response struct {
	writer ResponseWriter

	explicit   http.Header
	pending    reply
	finalizers []func(*Response)

	committed bool
	size      int64
}

// Status sets the response code without discarding the pending reply.
func (r *Response) Status(code int) *Response {
	r.pending.status = code

	return r
}

// Header sets an explicit field on the response. Explicit headers survive into
// the final reply, including an error rendered by the Mux, so middleware may add
// them even after next returns.
func (r *Response) Header(name, value string) *Response {
	r.headers().Set(name, value)

	return r
}

// Cookie appends a Set-Cookie field without replacing earlier cookies. Like
// Header, it survives into an error reply.
func (r *Response) Cookie(cookie *http.Cookie) *Response {
	if value := cookie.String(); value != "" {
		r.headers().Add("Set-Cookie", value)
	}

	return r
}

// Committed reports whether a final reply was sent or the connection hijacked.
func (r *Response) Committed() bool {
	return r.committed
}

// StatusCode returns the status of the pending reply, or 200 when none was set.
func (r *Response) StatusCode() int {
	if r.pending.status == 0 {
		return http.StatusOK
	}

	return r.pending.status
}

// WriteHeader commits status through the engine writer if not already committed.
func (r *Response) WriteHeader(status int) {
	if r.committed {
		return
	}

	r.writer.WriteHeader(status)
	r.pending.status, r.committed = status, true
}

// Write commits status 200 if needed, then writes the body to the engine writer.
func (r *Response) Write(data []byte) (int, error) {
	if !r.committed {
		r.WriteHeader(http.StatusOK)
	}

	n, err := r.writer.Write(data)
	r.size += int64(n)

	return n, err
}

// OnResponse registers fn to run once after the Mux resolves the final reply and
// before it is committed. It observes the final status and may add headers.
func (r *Response) OnResponse(fn func(*Response)) {
	if fn != nil {
		r.finalizers = append(r.finalizers, fn)
	}
}

// finalize runs the registered OnResponse callbacks once.
func (r *Response) finalize() {
	finalizers := r.finalizers
	r.finalizers = nil
	for _, fn := range finalizers {
		fn(r)
	}
}

// declared reports whether the caller declared any part of a reply.
func (r *Response) declared() bool {
	return r.pending.status != 0 || r.pending.contentType != "" || r.pending.location != "" ||
		r.pending.disposition != "" || r.writesBody()
}

// writesBody reports whether a body or deferred producer was declared.
func (r *Response) writesBody() bool {
	return r.pending.body != nil || r.pending.stream != nil
}

// skipsBody reports whether the declared status forbids a body. Content methods
// then declare the media type without encoding the payload.
func (r *Response) skipsBody() bool {
	return r.pending.status != 0 && !bodyAllowedForStatus(r.pending.status)
}

// reset discards the whole reply declaration, keeping the writer, explicit
// headers and finalizers, so an error handler builds a clean reply.
func (r *Response) reset() {
	r.pending = reply{}
}

// headers returns the explicit header map, allocating it on first use.
func (r *Response) headers() http.Header {
	if r.explicit == nil {
		r.explicit = make(http.Header)
	}

	return r.explicit
}

// setContentType records the media type for the current declaration unless the
// caller set an explicit Content-Type header.
func (r *Response) setContentType(contentType string) {
	if contentType == "" || r.explicit["Content-Type"] != nil {
		return
	}

	r.pending.contentType = contentType
}

// set records the body or deferred producer. Status and explicit headers already
// set survive; framework metadata follows the new declaration.
func (r *Response) set(contentType string, body []byte, stream func(*Context) error) {
	r.pending.body, r.pending.stream = body, stream
	r.setContentType(contentType)
}

// JSON sends value encoded as JSON.
func (r *Response) JSON(value any) error {
	if r.skipsBody() {
		r.set("application/json", nil, nil)
		return nil
	}

	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	r.set("application/json", data, nil)

	return nil
}

// XML sends value encoded as XML.
func (r *Response) XML(value any) error {
	if r.skipsBody() {
		r.set("application/xml; charset=utf-8", nil, nil)
		return nil
	}

	data, err := xml.Marshal(value)
	if err != nil {
		return err
	}

	r.set("application/xml; charset=utf-8", data, nil)

	return nil
}

// Text sends value as plain UTF-8 text.
func (r *Response) Text(value string) error {
	r.set("text/plain; charset=utf-8", []byte(value), nil)

	return nil
}

// HTML sends the supplied markup without escaping it.
func (r *Response) HTML(value string) error {
	r.set("text/html; charset=utf-8", []byte(value), nil)

	return nil
}

// Blob sends data with the given media type. An empty media type is detected from
// the content.
func (r *Response) Blob(data []byte, contentType string) error {
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}

	r.set(contentType, data, nil)

	return nil
}

// NoContent sends a 204 with no body.
func (r *Response) NoContent() error {
	if r.pending.status == 0 {
		r.pending.status = http.StatusNoContent
	}

	r.set("", nil, nil)

	return nil
}

// Redirect sends a 302 with a Location header and an empty body.
func (r *Response) Redirect(location string) error {
	if r.pending.status == 0 {
		r.pending.status = http.StatusFound
	}

	r.pending.location = location
	r.set("", nil, nil)

	return nil
}

// Render renders a configured template when the reply is sent.
func (r *Response) Render(name string, data any) error {
	if r.skipsBody() {
		r.set("text/html; charset=utf-8", nil, nil)
		return nil
	}

	r.set("text/html; charset=utf-8", nil, func(c *Context) error {
		return renderTemplate(c, name, data)
	})

	return nil
}

// renderTemplate renders the named template into the response writer.
func renderTemplate(c *Context, name string, data any) error {
	if c.services.renderer == nil {
		return errors.New("rest: renderer is not configured")
	}

	var buf bytes.Buffer
	if err := c.services.renderer.Render(c.Req.Context(), &buf, name, data); err != nil {
		return err
	}

	_, err := c.Response.writer.Write(buf.Bytes())

	return err
}

// Stream copies reader when the reply is sent. The caller owns reader and must
// keep it open until then; it is not closed here.
func (r *Response) Stream(reader io.Reader, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	r.set(contentType, nil, func(c *Context) error {
		if c.Req.Method() == http.MethodHead {
			return nil
		}

		_, err := io.Copy(c.Response.writer, reader)

		return err
	})

	return nil
}

// StreamFunc runs send when the reply is sent, except for HEAD and statuses that
// forbid a body.
func (r *Response) StreamFunc(send func(ResponseWriter) error) error {
	r.set("", nil, func(c *Context) error {
		if c.Req.Method() == http.MethodHead {
			return nil
		}

		return send(c.Response.writer)
	})

	return nil
}

// Flusher is an optional capability: an Engine flushes buffered output to the
// client. The signature matches http.Flusher on purpose, so the standard engine
// forwards it without a shim.
type Flusher interface {
	Flush()
}

// Flush sends buffered response data, for streaming replies that must reach the
// client before the handler returns. Engines without flush support report
// ErrNotSupported.
func (c *Context) Flush() error {
	flusher, ok := c.Response.writer.(Flusher)
	if !ok {
		return unsupported("flush")
	}

	flusher.Flush()

	return nil
}

// Download serves name as an attachment with the given filename.
func (c *Context) Download(name, filename string) error {
	if c.Response.explicit["Content-Disposition"] == nil {
		c.Response.pending.disposition = mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	}

	return c.File(name)
}

// PublishHeaders writes framework metadata and explicit headers to the engine
// writer without committing the reply. Capabilities that hand the reply to native
// code call it before producing output.
func (r *Response) PublishHeaders() {
	r.applyHeaders()
}

// Commit records a reply the serving Engine wrote itself, so committed, status and
// size stay accurate. status of zero keeps the declared status; size is the number
// of body bytes produced.
func (r *Response) Commit(status int, size int64) {
	if status != 0 {
		r.pending.status = status
	}

	r.size = size
	r.committed = true
}

// applyHeaders publishes framework metadata, then explicit headers so the
// caller's fields win. Cookies append to any already on the writer.
func (r *Response) applyHeaders() {
	r.publish("Content-Type", r.pending.contentType)
	r.publish("Location", r.pending.location)
	r.publish("Content-Disposition", r.pending.disposition)

	for name, values := range r.explicit {
		if name == "Set-Cookie" {
			for _, value := range values {
				r.writer.AddHeader(name, value)
			}

			continue
		}

		r.writer.SetHeader(name, values[0])
	}
}

// publish writes a framework metadata field unless an explicit header set it, so
// a caller's Header call always wins over the framework default.
func (r *Response) publish(name, value string) {
	if value != "" && r.explicit[name] == nil {
		r.writer.SetHeader(name, value)
	}
}

// write sends the declared reply, or nothing when the caller declared nothing. It
// runs after finalize.
func (r *Response) write(c *Context) error {
	if r.committed {
		return ErrResponseCommitted
	}

	if !r.writesBody() && r.pending.status == 0 {
		r.applyHeaders()
		return nil
	}

	status := r.StatusCode()
	if status < 200 || status > 599 {
		return fmt.Errorf("rest: invalid final status %d", status)
	}

	if bodyAllowedForStatus(status) && r.pending.stream != nil {
		return r.serve(c, status)
	}

	r.applyHeaders()
	r.WriteHeader(status)

	if !bodyAllowedForStatus(status) || len(r.pending.body) == 0 {
		return nil
	}

	_, err := r.Write(r.pending.body)

	return err
}

// serve runs a deferred producer, committing the status when it does not.
func (r *Response) serve(c *Context, status int) error {
	r.applyHeaders()

	if err := r.pending.stream(c); err != nil {
		return err
	}

	if !r.committed {
		r.WriteHeader(status)
	}

	return nil
}

// bodyAllowedForStatus reports whether status permits a response body.
func bodyAllowedForStatus(status int) bool {
	return status >= 200 &&
		status != http.StatusNoContent &&
		status != http.StatusResetContent &&
		status != http.StatusNotModified
}
