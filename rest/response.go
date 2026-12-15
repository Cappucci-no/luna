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
	"net/textproto"
	"strconv"

	"github.com/Cappucci-no/luna/rest/engine"
)

// Renderer renders a named template and must support concurrent calls.
type Renderer interface {
	Render(context.Context, io.Writer, string, any) error
}

// reply is the replaceable declaration of a response: its default status,
// framework metadata, body and deferred producer. Replacing the declaration
// replaces the whole reply; explicit headers and finalizers belong to Response.
type reply struct {
	status      int
	contentType string
	location    string
	disposition string
	body        []byte
	text        string
	produce     func(*Context) error
}

type responsePhase uint8

const (
	phasePending responsePhase = iota
	phaseFinalizing
	phaseFinalized
	phaseCommitted
)

// Response is the pending reply for one request. Its lifetime is never replaced;
// only the reply declaration is. Context embeds it and manages the request
// lifecycle.
//
// explicit status set through Status takes precedence over the declaration's
// default status. Once committed, status is the actual transmitted status.
type Response struct {
	writer ResponseWriter

	header     http.Header
	pending    reply
	finalizers []func(*Response)

	status int
	size   int64
	head   bool
	phase  responsePhase

	ctx       *Context
	producing bool
}

// Status sets the final response code without changing the pending declaration.
func (r *Response) Status(code int) *Response {
	switch r.phase {
	case phaseCommitted:
		return r
	case phaseFinalizing, phaseFinalized:
		panic("rest: cannot change status during finalization")
	}

	checkStatus(code)
	r.status = code

	return r
}

// StatusCode returns the explicit status, else the pending declaration's default,
// else 200.
func (r *Response) StatusCode() int {
	if r.status != 0 {
		return r.status
	}
	if r.pending.status != 0 {
		return r.pending.status
	}

	return http.StatusOK
}

// effectiveStatus is the final status a new declaration will have: the caller's
// explicit status when present, otherwise the declaration's own default.
func (r *Response) effectiveStatus(fallback int) int {
	if r.status != 0 {
		return r.status
	}

	return fallback
}

// Committed reports whether a final reply was sent or the connection hijacked.
func (r *Response) Committed() bool {
	return r.phase == phaseCommitted
}

// Size reports the number of body bytes accepted by the engine.
func (r *Response) Size() int64 {
	return r.size
}

func checkStatus(code int) {
	if code < 200 || code > 599 {
		panic("rest: invalid final response status")
	}
}

// set replaces the pending declaration. Replacing an existing declaration drops
// representation headers from the old reply while preserving ordinary headers
// and cookies.
func (r *Response) set(next reply) error {
	switch r.phase {
	case phaseCommitted:
		return ErrResponseCommitted
	case phaseFinalizing, phaseFinalized:
		return ErrResponseFinalizing
	}

	if r.pending.status != 0 {
		r.clearEntityHeaders()
	}

	r.pending = next

	return nil
}

func (r *Response) clearEntityHeaders() {
	r.normalizeHeaders()

	for _, name := range [...]string{
		"Content-Type",
		"Content-Length",
		"Content-Encoding",
		"Content-Disposition",
		"Content-Range",
		"Transfer-Encoding",
		"Trailer",
		"Location",
		"ETag",
		"Last-Modified",
	} {
		delete(r.header, name)
	}
}

// reset discards the declaration and explicit status while preserving the
// writer, ordinary explicit headers, cookies and finalizers. It is the only
// way back to the pending phase before commitment.
func (r *Response) reset() {
	if r.Committed() {
		return
	}

	r.status = 0
	r.pending = reply{}
	r.phase = phasePending
	r.producing = false
	r.clearEntityHeaders()
}

// declared reports whether a final status or reply content was declared.
func (r *Response) declared() bool {
	return r.status != 0 || r.pending.status != 0 || r.pending.contentType != "" ||
		r.pending.location != "" || r.pending.disposition != "" ||
		r.pending.body != nil || r.pending.text != "" || r.pending.produce != nil
}

// skipsBody reports whether the final status forbids a body. Content methods
// then keep the metadata without encoding the payload.
func (r *Response) skipsBody() bool {
	return !bodyAllowed(r.StatusCode())
}

// headers returns the explicit header map, allocating it on first use.
func (r *Response) headers() http.Header {
	if r.header == nil {
		r.header = make(http.Header)
	}

	return r.header
}

// normalizeHeaders folds non-canonical keys into their canonical spelling.
// Response.Header always stores canonical keys; native handlers that receive
// the header map directly may write lower-case keys, and validation and
// replacement must see those as the same headers.
func (r *Response) normalizeHeaders() {
	for name, values := range r.header {
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		if canonical == name {
			continue
		}
		delete(r.header, name)
		r.header[canonical] = append(r.header[canonical], values...)
	}
}

// Header sets an explicit response header. Calls after commitment are ignored.
func (r *Response) Header(name, value string) *Response {
	if !r.Committed() {
		r.headers().Set(name, value)
	}

	return r
}

// Cookie appends a Set-Cookie header. Calls after commitment are ignored.
func (r *Response) Cookie(cookie *http.Cookie) *Response {
	if cookie != nil && !r.Committed() {
		if value := cookie.String(); value != "" {
			r.headers().Add("Set-Cookie", value)
		}
	}

	return r
}

// JSON sends value encoded as JSON. A bodyless explicit final status keeps the
// media type and skips encoding.
func (r *Response) JSON(value any) error {
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK, contentType: "application/json"})
	}

	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return r.set(reply{status: http.StatusOK, contentType: "application/json", body: data})
}

// XML sends value encoded as XML.
func (r *Response) XML(value any) error {
	if !bodyAllowed(r.effectiveStatus(http.StatusOK)) {
		return r.set(reply{status: http.StatusOK, contentType: "application/xml; charset=utf-8"})
	}

	data, err := xml.Marshal(value)
	if err != nil {
		return err
	}

	return r.set(reply{status: http.StatusOK, contentType: "application/xml; charset=utf-8", body: data})
}

// Text sends value as plain UTF-8 text.
func (r *Response) Text(value string) error {
	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/plain; charset=utf-8",
		text:        value,
	})
}

// HTML sends the supplied markup without escaping it.
func (r *Response) HTML(value string) error {
	return r.set(reply{
		status:      http.StatusOK,
		contentType: "text/html; charset=utf-8",
		text:        value,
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

// Flush sends buffered response data, for streaming replies that must reach the
// client before the handler returns. A pending declaration is sent first;
// engines without flush support report ErrNotSupported without changing the
// response.
func (r *Response) Flush() error {
	flusher, ok := r.writer.(engine.Flusher)
	if !ok || !flusher.CanFlush() {
		return unsupported("flush")
	}

	if !r.Committed() {
		if r.producing {
			// A producer is already running; flushing commits its headers but
			// must not re-enter the producer.
			r.commit(r.StatusCode())
		} else if err := r.write(r.ctx); err != nil {
			return err
		}
	}

	return flusher.Flush()
}

// Download serves name as an attachment with the given filename.
func (c *Context) Download(name, filename string) error {
	if c.Response.header["Content-Disposition"] == nil {
		c.Response.pending.disposition = mime.FormatMediaType("attachment", map[string]string{"filename": filename})
	}

	return c.File(name)
}

// OnResponse registers fn to run once after the Mux resolves the final reply and
// before it is committed. It observes the final status and may add headers and
// cookies. Registration is accepted only while the declaration is pending.
func (r *Response) OnResponse(fn func(*Response)) {
	if fn != nil && r.phase == phasePending {
		r.finalizers = append(r.finalizers, fn)
	}
}

// finalize runs the registered OnResponse callbacks once. A panic still leaves
// the phase finalized, so recovery never executes callbacks a second time.
func (r *Response) finalize() {
	if r.phase != phasePending {
		return
	}

	r.phase = phaseFinalizing
	callbacks := r.finalizers
	r.finalizers = nil

	defer func() { r.phase = phaseFinalized }()

	for _, fn := range callbacks {
		fn(r)
	}
}

// commit validates and finalizes the declaration, publishes headers, enters the
// committed phase and then calls the engine writer. Entering the committed phase
// before the writer call prevents a second reply if the writer panics.
func (r *Response) commit(status int) {
	switch r.phase {
	case phaseCommitted:
		return
	case phaseFinalizing, phaseFinalized:
		panic("rest: recursive response commitment")
	}

	checkStatus(status)
	r.status = status
	r.finalize()
	r.validate(status)
	r.applyHeaders()

	r.phase = phaseCommitted
	r.writer.WriteHeader(status)
}

// WriteHeader commits status through the engine writer if not already committed.
func (r *Response) WriteHeader(status int) {
	r.commit(status)
}

// Write commits the final status, then writes p unless this is HEAD or the status
// forbids a body. A non-empty write to a bodyless status fails before commitment.
func (r *Response) Write(p []byte) (int, error) {
	status := r.StatusCode()
	if len(p) != 0 && !bodyAllowed(status) {
		return 0, http.ErrBodyNotAllowed
	}

	r.commit(status)

	if len(p) == 0 {
		return 0, nil
	}
	if r.head {
		return len(p), nil
	}

	n, err := r.writer.Write(p)
	r.size += int64(n)

	return n, err
}

// WriteString writes a string response body through the engine's string path.
// It follows the same status, HEAD and body-forbidden rules as Write.
func (r *Response) WriteString(s string) (int, error) {
	status := r.StatusCode()
	if len(s) != 0 && !bodyAllowed(status) {
		return 0, http.ErrBodyNotAllowed
	}

	r.commit(status)

	if len(s) == 0 {
		return 0, nil
	}
	if r.head {
		return len(s), nil
	}

	n, err := r.writer.WriteString(s)
	r.size += int64(n)

	return n, err
}

// produce runs a deferred reply producer and always clears the marker.
func (r *Response) produce(c *Context, fn func(*Context) error) error {
	r.producing = true
	defer func() { r.producing = false }()

	return fn(c)
}

// validate rejects header framing the framework cannot own or transmit.
func (r *Response) validate(status int) {
	r.normalizeHeaders()

	if _, ok := r.header["Transfer-Encoding"]; ok {
		panic("rest: Transfer-Encoding is managed by the engine")
	}
	if _, ok := r.header["Trailer"]; ok {
		panic("rest: response trailers are not supported")
	}

	if !bodyAllowed(status) {
		delete(r.header, "Content-Length")
		return
	}

	values, ok := r.header["Content-Length"]
	if !ok {
		return
	}
	if len(values) != 1 {
		panic("rest: multiple Content-Length headers")
	}
	if _, err := strconv.ParseUint(values[0], 10, 63); err != nil {
		panic("rest: invalid Content-Length")
	}
}

// write sends the declared reply, or nothing when the caller declared nothing.
// It returns nil once committed and propagates producer or writer errors.
func (r *Response) write(c *Context) error {
	if r.Committed() {
		return nil
	}

	status := r.StatusCode()
	response := r.pending

	if bodyAllowed(status) {
		if response.produce != nil {
			if err := r.produce(c, response.produce); err != nil {
				return err
			}
		} else if response.text != "" {
			if r.head && r.header["Content-Length"] == nil {
				r.headers().Set("Content-Length", strconv.Itoa(len(response.text)))
			}

			_, err := r.WriteString(response.text)

			return err
		} else if len(response.body) != 0 {
			if r.head && r.header["Content-Length"] == nil {
				r.headers().Set("Content-Length", strconv.Itoa(len(response.body)))
			}

			_, err := r.Write(response.body)

			return err
		}
	}

	if !r.Committed() {
		r.commit(r.StatusCode())
	}

	return nil
}

// applyHeaders publishes framework metadata, then explicit headers so the
// caller's fields win. Cookies append in order. It runs only during commit.
func (r *Response) applyHeaders() {
	r.publish("Content-Type", r.pending.contentType)
	r.publish("Location", r.pending.location)
	r.publish("Content-Disposition", r.pending.disposition)

	for name, values := range r.header {
		r.writer.DelHeader(name)

		for _, value := range values {
			r.writer.AddHeader(name, value)
		}
	}
}

// publish writes a framework metadata field unless an explicit header set it, so
// a caller's Header call always wins over the framework default.
func (r *Response) publish(name, value string) {
	if value != "" && r.header[name] == nil {
		r.writer.SetHeader(name, value)
	}
}

// HTTPWriter adapts the pending reply to net/http's ResponseWriter for native
// handlers and file serving. Header mutations affect the same explicit map that
// commit publishes; status, size, HEAD handling and Flush all flow through
// Response. Pending framework metadata is moved into that map first so native
// code can inspect or delete it.
func (r *Response) HTTPWriter() http.ResponseWriter {
	r.mergeMetadata()

	base := httpWriter{response: r}
	if flusher, ok := r.writer.(engine.Flusher); ok && flusher.CanFlush() {
		return flushWriter{httpWriter: base}
	}

	return base
}

// mergeMetadata moves framework metadata into the explicit header map while
// preserving an existing explicit value.
func (r *Response) mergeMetadata() {
	if r.Committed() {
		return
	}

	r.mergeHeader("Content-Type", r.pending.contentType)
	r.mergeHeader("Location", r.pending.location)
	r.mergeHeader("Content-Disposition", r.pending.disposition)
	r.pending.contentType, r.pending.location, r.pending.disposition = "", "", ""
}

func (r *Response) mergeHeader(name, value string) {
	if value == "" {
		return
	}
	if r.header[name] == nil {
		r.headers().Set(name, value)
	}
}

// httpWriter is the constrained net/http view of a Response. It deliberately
// exposes neither the engine writer nor an Unwrap escape hatch.
type httpWriter struct {
	response *Response
}

func (w httpWriter) Header() http.Header         { return w.response.headers() }
func (w httpWriter) WriteHeader(status int)      { w.response.WriteHeader(status) }
func (w httpWriter) Write(p []byte) (int, error) { return w.response.Write(p) }
func (w httpWriter) WriteString(s string) (int, error) {
	return w.response.WriteString(s)
}

// flushWriter adds flush capabilities only when the engine's writer can flush.
// Flush satisfies http.Flusher; FlushError lets http.ResponseController report
// the actual transport error.
type flushWriter struct {
	httpWriter
}

func (w flushWriter) Flush()            { _ = w.response.Flush() }
func (w flushWriter) FlushError() error { return w.response.Flush() }

// bodyAllowed reports whether status permits a response body.
func bodyAllowed(status int) bool {
	switch status {
	case http.StatusNoContent,
		http.StatusResetContent,
		http.StatusNotModified:
		return false
	default:
		return status >= 200
	}
}
