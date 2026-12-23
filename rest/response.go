package rest

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
)

var (
	_ http.ResponseWriter = (*Response)(nil)
	_ http.Flusher        = (*Response)(nil)

	_ io.StringWriter = (*Response)(nil)
)

var (
	ErrResponseCommitted  = errors.New("rest: response already committed")
	ErrResponseFinalizing = errors.New("rest: response is finalizing")
)

type (
	// A Response manages the HTTP response for a single request.
	Response struct {
		ctx    *Context
		writer http.ResponseWriter
		header http.Header

		pending    responseData
		success    reply
		finalizers []func(*Response)

		size  int64
		head  bool
		phase responsePhase
	}

	// A reply is returned directly by a handler. Successful replies reuse
	// Response.success and must not be retained beyond the request.
	reply struct {
		response *Response
		err      error
	}

	responseData struct {
		status      int
		contentType string
		location    string
		disposition string

		file    string
		body    []byte
		text    string
		produce func(*Context) error

		headerReady bool
		isFile      bool // An empty path still goes through net/http.
	}

	responsePhase uint8
)

const (
	phasePending responsePhase = iota
	phaseError                 // The resolved status alone does not constitute a reply.
	phaseFinalizing
	phaseFinalized
	phaseCommitted
)

// StatusCode returns the current response status.
// The default is http.StatusOK.
//
//	code := c.Resp.StatusCode()
func (r *Response) StatusCode() int {
	if r.pending.status != 0 {
		return r.pending.status
	}

	return http.StatusOK
}

// Header returns the active header map. After a reply is declared, changes
// belong to that reply and are discarded if it is replaced. Middleware should
// call Header again after next returns to access the new reply.
//
//	c.Resp.Header().Set("X-Request-ID", id)
func (r *Response) Header() http.Header {
	if r.Committed() || !r.declared() {
		return r.writer.Header()
	}
	if !r.pending.headerReady {
		base := r.writer.Header()
		if r.header == nil {
			r.header = make(http.Header, len(base))
		}
		for name, values := range base {
			r.header[name] = slices.Clone(values)
		}
		r.pending.publish(r.header)
		r.pending.headerReady = true
	}
	return r.header
}

// Committed reports whether the response has been committed.
//
//	ok := c.Resp.Committed()
//	// ok -> true: headers are locked and the reply is final
//	// ok -> false: headers may be modified and a new reply may be declared
func (r *Response) Committed() bool {
	return r.phase == phaseCommitted
}

// Size returns the number of bytes written to the response body.
//
//	n := c.Resp.Size()
//	// n -> 0: no body bytes have been written yet
//	// n -> >0: the number of body bytes written so far
func (r *Response) Size() int64 {
	return r.size
}

// OnResponse registers a callback to run before the response is committed.
// Nil callbacks and registrations after finalization begins are ignored.
//
//	c.OnResponse(func(r *rest.Response) {
//		r.Header().Set("X-Version", "1")
//	})
func (r *Response) OnResponse(fn func(*Response)) {
	if fn != nil && (r.phase == phasePending || r.phase == phaseError) {
		r.finalizers = append(r.finalizers, fn)
	}
}

// WriteHeader commits the first final status. Later calls are ignored.
//
//	r.WriteHeader(http.StatusCreated)
func (r *Response) WriteHeader(status int) {
	if r.Committed() {
		return
	}
	checkStatus(status)

	// Only override a successful file response. Keep range and conditional statuses.
	if status == http.StatusOK && r.pending.isFile {
		status = r.StatusCode()
	}
	r.commit(status)
}

func (r *Response) Write(p []byte) (int, error) {
	return r.writeData(p, "")
}

func (r *Response) WriteString(s string) (int, error) {
	return r.writeData(nil, s)
}

// Flush implements http.Flusher. Use FlushError to check for write failures.
//
//	r.Flush()
func (r *Response) Flush() {
	_ = r.FlushError()
}

// FlushError writes the pending response and flushes the underlying writer.
//
//	return r.FlushError()
func (r *Response) FlushError() error {
	if !r.Committed() {
		if err := r.write(); err != nil {
			return err
		}
	}

	return http.NewResponseController(r.writer).Flush()
}

// Status sets the pending response status.
//
//	return c.JSON(user).Status(http.StatusCreated)
func (r *reply) Status(code int) *reply {
	if r.err == nil {
		checkStatus(code)
		r.response.pending.status = code
	}
	return r
}

// Header sets a response header.
//
//	return c.Text("ok").Header("X-Version", "1")
func (r *reply) Header(key, value string) *reply {
	if r.err == nil {
		r.response.Header().Set(key, value)
	}
	return r
}

// Cookie appends a Set-Cookie header.
//
//	return c.JSON(user).Cookie(cookie)
func (r *reply) Cookie(cookie *http.Cookie) *reply {
	if r.err == nil {
		http.SetCookie(r.response, cookie)
	}
	return r
}

func (r *reply) Error() string {
	if r.err != nil {
		return r.err.Error()
	}
	return ""
}

func (r *reply) Unwrap() error {
	return r.err
}

func (r *Response) set(next responseData) *reply {
	switch r.phase {
	case phaseCommitted:
		return &reply{err: ErrResponseCommitted}
	case phaseFinalizing, phaseFinalized:
		return &reply{err: ErrResponseFinalizing}
	case phaseError:
		next.status = r.pending.status
		r.phase = phasePending
	case phasePending:
		if r.pending.status != 0 {
			r.clearEntityHeaders()
		}
	}

	r.pending = next
	r.success.response = r
	return &r.success
}

func (r *Response) declared() bool {
	return r.pending.status != 0 && r.phase != phaseError
}

// reset discards stale reply metadata before rendering an error.
func (r *Response) reset() {
	r.clearEntityHeaders()
	r.pending = responseData{}
	r.phase = phasePending
}

func (r *Response) resetFallback() {
	r.reset()
	r.finalizers = nil
}

// write sends the current reply, including a deferred producer at most once.
func (r *Response) write() error {
	p := &r.pending
	if bodyAllowed(r.StatusCode()) {
		switch {
		case p.isFile:
			r.ctx.serveFile(p.file)
		case p.produce != nil && !r.head:
			// A producer may flush before its first write.
			produce := p.produce
			p.produce = nil
			if err := produce(r.ctx); err != nil {
				return err
			}
		case p.text != "" || len(p.body) != 0:
			if r.head {
				h := r.Header()
				if h.Get("Content-Length") == "" {
					h.Set("Content-Length", strconv.Itoa(len(p.text)+len(p.body)))
				}
			}
			_, err := r.writeData(p.body, p.text)
			return err
		}
	}

	r.commitPending(r.StatusCode())
	return nil
}

func (r *Response) writeData(p []byte, s string) (int, error) {
	n := len(p) + len(s)
	status := r.StatusCode()
	if n != 0 && !bodyAllowed(status) {
		return 0, http.ErrBodyNotAllowed
	}

	r.commitPending(status)
	if n == 0 || r.head {
		return n, nil
	}

	var err error
	if p != nil {
		n, err = r.writer.Write(p)
	} else {
		n, err = io.WriteString(r.writer, s)
	}
	r.size += int64(n)
	return n, err
}

// commitPending uses the validated status of the current reply.
func (r *Response) commitPending(status int) {
	if !r.Committed() {
		r.commit(status)
	}
}

func (r *Response) commit(status int) {
	if r.phase == phaseFinalizing || r.phase == phaseFinalized {
		panic("rest: recursive response commitment")
	}

	r.pending.status = status
	r.finalize()
	h := r.writer.Header()
	if r.pending.headerReady {
		validateHeaders(r.header, status)
		clear(h)
		maps.Copy(h, r.header)
	} else {
		validateHeaders(h, status)
		r.pending.publish(h)
	}
	if id := r.ctx.Req.ID(); id != "" && h.Get(RequestIDHeader) == "" {
		h.Set(RequestIDHeader, id)
	}

	r.phase = phaseCommitted
	r.writer.WriteHeader(status)
}

func (r *Response) finalize() {
	r.phase = phaseFinalizing
	callbacks := r.finalizers
	r.finalizers = nil

	defer func() { r.phase = phaseFinalized }()

	for _, fn := range callbacks {
		fn(r)
	}
}

func validateHeaders(h http.Header, status int) {
	if _, ok := h["Transfer-Encoding"]; ok {
		panic("rest: Transfer-Encoding is managed by net/http")
	}
	if _, ok := h["Trailer"]; ok {
		panic("rest: response trailers are not supported")
	}

	if !bodyAllowed(status) {
		delete(h, "Content-Length")
		return
	}

	values, ok := h["Content-Length"]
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

// publish fills in defaults without overwriting explicit headers.
func (d *responseData) publish(h http.Header) {
	if d.contentType != "" && h.Get("Content-Type") == "" {
		h.Set("Content-Type", d.contentType)
	}
	if d.location != "" && h.Get("Location") == "" {
		h.Set("Location", d.location)
	}
	if d.disposition != "" && h.Get("Content-Disposition") == "" {
		h.Set("Content-Disposition", d.disposition)
	}
}

func (r *Response) clearEntityHeaders() {
	clear(r.header)
	h := r.writer.Header()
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
		delete(h, name)
	}
}

func checkStatus(code int) {
	if code < 200 || code > 599 {
		panic("rest: invalid final response status")
	}
}

func bodyAllowed(status int) bool {
	return status != http.StatusNoContent &&
		status != http.StatusResetContent &&
		status != http.StatusNotModified
}
