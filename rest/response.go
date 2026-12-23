package rest

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
)

var (
	_ http.ResponseWriter = (*Context)(nil)
	_ http.Flusher        = (*Context)(nil)
	_ io.StringWriter     = (*Context)(nil)

	_ http.ResponseWriter = (*Response)(nil)
	_ http.Flusher        = (*Response)(nil)
	_ io.StringWriter     = (*Response)(nil)
)

var ErrResponseCommitted = errors.New("rest: response already committed")

type (
	headerDefault struct {
		key   string
		value string
	}

	// A reply is returned directly by a handler. Successful replies reuse
	// response.result, whose err holds a terminal response failure.
	reply struct {
		response *Response
		err      error
	}

	// A Response manges the HTTP response for a single request.
	Response struct {
		ctx    *Context
		writer http.ResponseWriter
		header http.Header

		pending  responseData
		defaults []headerDefault
		result   reply

		size  int64
		head  bool
		phase responsePhase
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

		isFile bool // An empty path still goes through net/http.
	}

	responsePhase uint8
)

const (
	phasePending responsePhase = iota
	phaseReply
	phaseCommitted
)

// Header returns the request's single stable response header map.
// Changes take effect at commit and are never discarded or copied between
// maps when a response is replaced. Use the standard http.Header API.
//
//	c.Header().Set("Cache-Control", "no-store")
//	c.Header().Del("X-Debug")
func (c *Context) Header() http.Header {
	return c.Resp.header
}

// Status stages the final response status without committing. Before a reply
// is declared it supplies the next declaration's status; after a declaration
// it changes that reply. A later declaration uses its own default status.
//
//	c.Status(http.StatusCreated)
//	return c.JSON(user)
func (c *Context) Status(code int) *Context {
	c.Resp.stageStatus(code)
	return c
}

// StatusCode returns the current response status. The default is 200.
func (c *Context) StatusCode() int {
	return c.Resp.StatusCode()
}

// Cookie appends a Set-Cookie header to the stable response header map.
//
//	c.Cookie(&http.Cookie{Name: "session", Value: id})
func (c *Context) Cookie(cookie *http.Cookie) *Context {
	http.SetCookie(&c.Resp, cookie)
	return c
}

// WriteHeader commits the response immediately using the standard
// http.ResponseWriter semantics. The first call wins.
func (c *Context) WriteHeader(status int) {
	c.Resp.WriteHeader(status)
}

// Write writes response body bytes through the framework's commit path.
func (c *Context) Write(p []byte) (int, error) {
	return c.Resp.Write(p)
}

// WriteString writes a response body string through the framework's commit path.
func (c *Context) WriteString(s string) (int, error) {
	return c.Resp.WriteString(s)
}

// Flush implements http.Flusher. Use FlushError to check for write failures.
func (c *Context) Flush() {
	c.Resp.Flush()
}

// FlushError writes any pending response and flushes the underlying writer.
func (c *Context) FlushError() error {
	return c.Resp.FlushError()
}

// Header returns the active header map. It is the same map for the lifetime
// of the request, before and after a reply is declared and after commit.
func (r *Response) Header() http.Header {
	return r.header
}

// StatusCode returns the current response status.
func (r *Response) StatusCode() int {
	if r.result.err != nil && !r.Committed() {
		return http.StatusInternalServerError
	}
	if r.pending.status != 0 {
		return r.pending.status
	}

	return http.StatusOK
}

// Committed reports whether the response has been committed.
func (r *Response) Committed() bool {
	return r.phase == phaseCommitted
}

// Size returns the number of bytes written to the response body.
func (r *Response) Size() int64 {
	return r.size
}

// WriteHeader commits the response with the given status.
func (r *Response) WriteHeader(status int) {
	if r.Committed() || r.result.err != nil {
		return
	}
	checkStatus(status)

	// Only override a successful file response. Keep range and conditional statuses.
	if status == http.StatusOK && r.pending.isFile {
		status = r.StatusCode()
	}
	r.commit(status)
}

// Write writes bytes the response body.
func (r *Response) Write(p []byte) (int, error) {
	return r.writeData(p, "")
}

// WriteString writes a string to the response body.
func (r *Response) WriteString(s string) (int, error) {
	return r.writeData(nil, s)
}

// Flush flushes the response, discarding any error.
func (r *Response) Flush() {
	_ = r.FlushError()
}

// Flush writes any pending response and flushes the underlying writer.
func (r *Response) FlushError() error {
	if r.result.err != nil && !r.Committed() {
		return r.result.err
	}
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
		r.response.stageStatus(code)
	}
	return r
}

// Header sets an explicit response header on the stable header map.
// Setting a header marks it as user-owned, so a later response replacement
// keeps it even when the value equals the framework-generated default.
//
//	return c.Text("ok").Header("X-Version", "1")
func (r *reply) Header(key, value string) *reply {
	if r.err == nil {
		r.response.header.Set(key, value)
		r.response.takeOwnership(key)
	}
	return r
}

// WithoutHeader deletes headers from the stable response header map.
// Deletion takes effect at the current position in the response sequence.
//
//	return c.JSON(user).WithoutHeader("Content-Type", "X-Debug")
func (r *reply) WithoutHeader(keys ...string) *reply {
	if r.err == nil {
		for _, key := range keys {
			r.response.header.Del(key)
			r.response.takeOwnership(key)
		}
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

// Error returns the response error message.
func (r *reply) Error() string {
	if r.err != nil {
		return r.err.Error()
	}
	return ""
}

// Unwrap returns the underlying response error.
func (r *reply) Unwrap() error {
	return r.err
}

func (r *Response) stageStatus(code int) {
	checkStatus(code)
	if r.result.err != nil || r.Committed() {
		return
	}
	r.pending.status = code
}

func (r *Response) set(next responseData) *reply {
	if r.result.err != nil {
		return &r.result
	}
	if r.Committed() {
		return &reply{err: ErrResponseCommitted}
	}

	previousStatus := r.pending.status
	if r.phase != phasePending {
		r.retractDefaults()
	}
	if previousStatus != 0 && r.phase != phaseReply {
		next.status = previousStatus
	}

	r.pending = next
	r.phase = phaseReply
	r.applyDefaults()
	r.result.response = r
	return &r.result
}

// reset discards reply metadata before error rendering or fallback. It keeps
// defaults staged before the first reply only when keepStaged is true.
func (r *Response) reset(keepStaged bool) {
	if !keepStaged || r.phase != phasePending {
		r.retractDefaults()
	}
	r.pending = responseData{}
	r.phase = phasePending
	delete(r.header, "Content-Length")
	delete(r.header, "Transfer-Encoding")
	delete(r.header, "Trailer")
}

func (r *Response) resetFallback() {
	r.reset(false)
	r.result = reply{response: r}
}

func (r *Response) setFallback() {
	r.resetFallback()
	r.pending = responseData{
		status:      http.StatusInternalServerError,
		contentType: "application/json",
		body:        []byte(`{"message":"Internal Server Error"}`),
	}
	r.phase = phaseReply
	r.applyDefaults()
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
				if _, ok := r.header["Content-Length"]; !ok {
					r.header.Set("Content-Length", strconv.Itoa(len(p.text)+len(p.body)))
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
	if r.result.err != nil {
		return 0, r.result.err
	}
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
	r.pending.status = status
	validateHeaders(r.header, status)

	h := r.writer.Header()
	clear(h)
	for name, values := range r.header {
		h[name] = slices.Clone(values)
	}

	r.defaults = nil
	r.phase = phaseCommitted
	r.writer.WriteHeader(status)
}

// applyDefaults fills reply defaults into the stable map when the key is
// absent, recording each generated value so a replacement can retract it.
// Defaults staged before an error reply are preserved.
func (r *Response) applyDefaults() {
	for _, d := range [...]struct {
		key   string
		value string
	}{
		{"Content-Type", r.pending.contentType},
		{"Location", r.pending.location},
		{"Content-Disposition", r.pending.disposition},
	} {
		if d.value == "" {
			continue
		}
		key := http.CanonicalHeaderKey(d.key)
		if _, exists := r.header[key]; exists {
			continue
		}
		r.header.Set(key, d.value)
		r.defaults = append(r.defaults, headerDefault{
			key:   key,
			value: d.value,
		})
	}
}

// stageAllow records the automatic Allow header as a generated default before
// a reply exists, so error rendering sees it and replacement can retract it.
func (r *Response) stageAllow(allow string) {
	if _, exists := r.header["Allow"]; exists {
		return
	}
	r.header.Set("Allow", allow)
	r.defaults = append(r.defaults, headerDefault{key: "Allow", value: allow})
}

// retractDefaults removes defaults generated by the previous reply that the
// user has not changed or deleted. User-owned headers always survive.
func (r *Response) retractDefaults() {
	for _, d := range r.defaults {
		if values, ok := r.header[d.key]; ok && len(values) == 1 && values[0] == d.value {
			delete(r.header, d.key)
		}
	}
	r.defaults = nil
}

// takeOwnership stops a generated default from being retracted later, even
// when the user sets the exact same value through a controlled API.
func (r *Response) takeOwnership(key string) {
	key = http.CanonicalHeaderKey(key)
	r.defaults = slices.DeleteFunc(r.defaults, func(d headerDefault) bool {
		return d.key == key
	})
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
