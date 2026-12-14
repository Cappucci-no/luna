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
	"strings"
)

// Renderer renders a named template and must support concurrent calls.
type Renderer interface {
	Render(context.Context, io.Writer, string, any) error
}

// reply is the replaceable declaration of a response: its status, framework
// metadata, body and deferred producer. The Kernel replaces the whole reply when
// a handler fails, so an error handler starts from a clean declaration while the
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
// lifecycle. An engine reply for an unmatched route is held separately on the
// Kernel and used only when nothing was declared here.
type Response struct {
	writer responseWriter

	explicit   http.Header
	pending    reply
	finalizers []func(*Response)
}

// Status sets the response code without discarding the pending reply.
func (r *Response) Status(code int) *Response {
	r.pending.status = code

	return r
}

// Header sets an explicit field on the response. Explicit headers survive into
// the final reply, including an error rendered by the Kernel, so middleware may
// add them even after next returns.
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

// Committed reports whether a final response was sent or the connection
// hijacked.
func (r *Response) Committed() bool {
	return r.writer.Committed()
}

// StatusCode returns the status of the pending reply, or 200 when none was set.
// It observes the final status, including one an error handler chose.
func (r *Response) StatusCode() int {
	if r.pending.status == 0 {
		return http.StatusOK
	}

	return r.pending.status
}

// OnResponse registers fn to run once, after the Kernel resolves the final reply
// and before it is committed. It observes the final status and may add headers.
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

// Blob sends data with the given media type. An empty media type is detected
// from the content.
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

// Render renders a configured template when the response is sent.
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
	renderer := c.Req.kernel.renderer
	if renderer == nil {
		return errors.New("rest: renderer is not configured")
	}

	var buf bytes.Buffer
	if err := renderer.Render(c.Req.Context(), &buf, name, data); err != nil {
		return err
	}

	_, err := c.Response.writer.Write(buf.Bytes())

	return err
}

// Stream copies reader when the response is sent. The caller owns reader and
// must keep it open until then. It is not closed here.
func (r *Response) Stream(reader io.Reader, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	r.set(contentType, nil, func(c *Context) error {
		if c.Req.Method() == http.MethodHead {
			return nil
		}

		_, err := c.Response.writer.ReadFrom(reader)

		return err
	})

	return nil
}

// StreamFunc runs send when the response is sent, except for HEAD and statuses
// that forbid a body. Use http.NewResponseController(w) for flushing.
func (r *Response) StreamFunc(send func(http.ResponseWriter) error) error {
	r.set("", nil, func(c *Context) error {
		if c.Req.Method() == http.MethodHead {
			return nil
		}

		return send(&c.Response.writer)
	})

	return nil
}

// File delegates conditional requests, ranges and file errors to net/http.
func (r *Response) File(name string) error {
	r.set("", nil, func(c *Context) error {
		w := &c.Response.writer
		if files := c.Req.kernel.files; files != nil {
			http.ServeFileFS(w, c.Req.Request, files, name)
		} else {
			http.ServeFile(w, c.Req.Request, name)
		}

		return w.writeErr
	})

	return nil
}

// Download serves name as an attachment with the given filename.
func (r *Response) Download(name, filename string) error {
	if r.explicit["Content-Disposition"] == nil {
		r.pending.disposition = mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	}

	return r.File(name)
}

// ServeHTTP schedules a standard handler with the final request.
func (r *Response) ServeHTTP(handler http.Handler) error {
	r.set("", nil, func(c *Context) error {
		w := &c.Response.writer
		handler.ServeHTTP(w, c.Req.Request)

		return w.writeErr
	})

	return nil
}

// applyHeaders publishes framework metadata, then explicit headers so the
// caller's fields win. Cookies append to any already on the writer.
func (r *Response) applyHeaders() {
	h := r.writer.Header()

	r.publish(h, "Content-Type", r.pending.contentType)
	r.publish(h, "Location", r.pending.location)
	r.publish(h, "Content-Disposition", r.pending.disposition)

	for k, vs := range r.explicit {
		if k == "Set-Cookie" && len(h[k]) != 0 {
			h[k] = append(h[k], vs...)
		} else {
			h[k] = vs
		}
	}
}

// publish writes a framework metadata field unless an explicit header already
// set it, so a caller's Header call always wins over the framework default.
func (r *Response) publish(h http.Header, name, value string) {
	if value != "" && r.explicit[name] == nil {
		h.Set(name, value)
	}
}

// write sends the declared reply, or the routing engine's reply when the caller
// declared only headers (or nothing). It runs after finalize.
func (r *Response) write(c *Context) error {
	w := &r.writer
	if w.Committed() {
		return ErrResponseCommitted
	}

	if !r.writesBody() && r.pending.status == 0 {
		return r.writeHeadersOnly(c)
	}

	status := r.StatusCode()
	if status < 200 || status > 599 {
		return fmt.Errorf("rest: invalid final status %d", status)
	}

	if bodyAllowedForStatus(status) && r.pending.stream != nil {
		return r.serve(c, status)
	}

	return r.writeBody(w, status)
}

// writeHeadersOnly publishes headers and defers to the engine reply.
func (r *Response) writeHeadersOnly(c *Context) error {
	r.applyHeaders()

	return c.writeEngine()
}

// writeBody commits status with the in-memory body, if the status allows one.
func (r *Response) writeBody(w *responseWriter, status int) error {
	r.applyHeaders()
	w.WriteHeader(status)

	if !bodyAllowedForStatus(status) || len(r.pending.body) == 0 {
		return nil
	}

	_, err := w.Write(r.pending.body)

	return err
}

// serve runs a deferred response and restores headers if it fails before
// committing the connection.
func (r *Response) serve(c *Context, status int) error {
	w := &r.writer
	orig := w.Header().Clone()
	pending := w.pendingStatus

	defer func() {
		w.pendingStatus = pending
		if !w.Committed() {
			w.status = 0
			restoreHeader(w.Header(), orig)
		}
	}()

	r.applyHeaders()
	w.pendingStatus = status

	if err := r.pending.stream(c); err != nil {
		return err
	}

	if w.writeErr != nil {
		return w.writeErr
	}

	if !w.Committed() {
		w.WriteHeader(status)
	}

	return nil
}

// restoreHeader replaces dst with the fields of src.
func restoreHeader(dst, src http.Header) {
	clear(dst)
	for k, vs := range src {
		dst[k] = vs
	}
}

// writeEngine publishes a reply the routing engine produced for an unmatched
// route, such as a redirect. Engine headers come first; explicit headers set on
// the reply override them. A matched route leaves match.code at zero, so there
// is nothing left to send.
func (c *Context) writeEngine() error {
	m := &c.match
	if m.code == 0 {
		return nil
	}

	w := &c.Response.writer
	w.pendingStatus = m.code

	for k, vs := range m.header {
		if k == "Set-Cookie" && len(w.Header()[k]) != 0 {
			w.Header()[k] = append(w.Header()[k], vs...)
		} else {
			w.Header()[k] = vs
		}
	}

	for k, vs := range c.Response.explicit {
		if k == "Set-Cookie" && len(w.Header()[k]) != 0 {
			w.Header()[k] = append(w.Header()[k], vs...)
		} else {
			w.Header()[k] = vs
		}
	}

	w.WriteHeader(m.code)

	// net/http omits the redirect HTML body when the reply already carries a
	// non-HTML Content-Type; mirror that so an engine redirect matches a native
	// one, including the body.
	if !bodyAllowedForStatus(m.code) || len(m.body) == 0 {
		return nil
	}

	if ct := w.Header().Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "text/html") {
		return nil
	}

	_, err := w.Write(m.body)

	return err
}

// bodyAllowedForStatus reports whether status permits a response body.
func bodyAllowedForStatus(status int) bool {
	return status >= 200 &&
		status != http.StatusNoContent &&
		status != http.StatusResetContent &&
		status != http.StatusNotModified
}
