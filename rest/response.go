package rest

import (
	"io"
	"net/http"
	"strconv"
)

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
	writer http.ResponseWriter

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

// Size reports the number of body bytes accepted by the writer.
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
		delete(r.headers(), name)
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

// resetFallback also drops finalizers, so neither a custom error renderer nor a
// callback from the failed reply can influence the framework's fixed 500.
func (r *Response) resetFallback() {
	r.reset()
	r.finalizers = nil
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

// headers returns the header map of the underlying response writer. It is the
// single header map for the request: explicit headers, framework metadata and
// validation all read and write it.
func (r *Response) headers() http.Header {
	return r.writer.Header()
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

// Flush sends buffered response data, for streaming replies that must reach the
// client before the handler returns. A pending declaration is sent first. When
// the connection cannot flush, net/http reports that through the returned error
// without changing the response.
func (r *Response) Flush() error {
	if !r.Committed() {
		if r.producing {
			// A producer is already running; flushing commits its headers but
			// must not re-enter the producer.
			r.commit(r.StatusCode())
		} else if err := r.write(r.ctx); err != nil {
			return err
		}
	}

	return http.NewResponseController(r.writer).Flush()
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
// committed phase and then calls the http writer. Entering the committed phase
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
	r.publishMetadata()

	r.phase = phaseCommitted
	r.writer.WriteHeader(status)
}

// WriteHeader commits status through the http writer if not already committed.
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

// WriteString writes a string response body through the writer string path.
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

	n, err := io.WriteString(r.writer, s)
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
	header := r.headers()

	if _, ok := header["Transfer-Encoding"]; ok {
		panic("rest: Transfer-Encoding is managed by net/http")
	}
	if _, ok := header["Trailer"]; ok {
		panic("rest: response trailers are not supported")
	}

	if !bodyAllowed(status) {
		delete(header, "Content-Length")
		return
	}

	values, ok := header["Content-Length"]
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
			if r.head && r.headers().Get("Content-Length") == "" {
				r.headers().Set("Content-Length", strconv.Itoa(len(response.text)))
			}

			_, err := r.WriteString(response.text)

			return err
		} else if len(response.body) != 0 {
			if r.head && r.headers().Get("Content-Length") == "" {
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

// publishMetadata writes framework metadata into the response header map. An
// explicit header for the same field already set by the caller wins, because the
// framework only fills a field it does not find.
func (r *Response) publishMetadata() {
	header := r.headers()

	r.publish(header, "Content-Type", r.pending.contentType)
	r.publish(header, "Location", r.pending.location)
	r.publish(header, "Content-Disposition", r.pending.disposition)
}

// publish writes one framework metadata field unless an explicit header set it.
func (r *Response) publish(header http.Header, name, value string) {
	if value != "" && header.Get(name) == "" {
		header.Set(name, value)
	}
}

// HTTPWriter adapts the pending reply to net/http's ResponseWriter for standard
// handlers and file serving. Header mutations reach the same map commit publishes;
// status, size, HEAD handling and Flush all flow through Response. Pending
// framework metadata is moved into that map first so the handler can inspect or
// delete it.
func (r *Response) HTTPWriter() http.ResponseWriter {
	r.mergeMetadata()

	return httpWriter{response: r}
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
	if r.headers().Get(name) == "" {
		r.headers().Set(name, value)
	}
}

// httpWriter is the net/http view of a Response. Status, size, HEAD handling and
// flushes stay owned by Response, so a standard handler cannot desynchronize the
// accounting.
type httpWriter struct {
	response *Response
}

func (w httpWriter) Header() http.Header { return w.response.headers() }

func (w httpWriter) WriteHeader(status int) { w.response.WriteHeader(status) }

func (w httpWriter) Write(p []byte) (int, error) { return w.response.Write(p) }

func (w httpWriter) WriteString(s string) (int, error) {
	return w.response.WriteString(s)
}

func (w httpWriter) Flush() { _ = w.response.Flush() }

func (w httpWriter) FlushError() error { return w.response.Flush() }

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
