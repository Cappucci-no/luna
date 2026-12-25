package rest

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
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

// ErrResponseCommitted is returned when a reply targets an already committed response.
var ErrResponseCommitted = errors.New("rest: response already committed")

type (
	// A Response manages the HTTP response for a single request.
	Response struct {
		ctx    *Context
		writer http.ResponseWriter
		header http.Header

		pending  responseData
		allow    string
		defaults uint8
		result   reply

		size  int64
		head  bool
		phase responsePhase
	}

	// A reply is returned directly by a handler. Successful replies reuse
	// Response.result; err records a failure to declare or commit the reply.
	reply struct {
		response *Response
		err      error
	}

	responseData struct {
		status      int
		contentType string
		location    string
		disposition string

		files   fs.FS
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

const (
	defaultContentType uint8 = 1 << iota
	defaultLocation
	defaultDisposition
	defaultAllow
)

// Header returns the stable response header map.
// Changes take effect at commit and are retained across response replacement.
func (c *Context) Header() http.Header {
	return c.Resp.header
}

// Status stages the response status without committing.
// Before a reply it supplies the next declaration's status; after one
// it changes that reply. A later declaration uses its own default status.
//
//	c.Status(http.StatusCreated)
//	return c.JSON(user)
func (c *Context) Status(status int) *Context {
	c.Resp.stageStatus(status)
	return c
}

// StatusCode returns the current response status, 200 by default.
//
//	code := c.StatusCode()
func (c *Context) StatusCode() int {
	return c.Resp.StatusCode()
}

// Cookie appends a Set-Cookie header to the response.
//
//	c.Cookie(&http.Cookie{Name: "session", Value: id})
func (c *Context) Cookie(cookie *http.Cookie) *Context {
	http.SetCookie(&c.Resp, cookie)
	return c
}

// WriteHeader commits the response immediately with status.
// The first call wins.
func (c *Context) WriteHeader(status int) {
	c.Resp.WriteHeader(status)
}

// Write writes body bytes through the framework's commit path.
func (c *Context) Write(p []byte) (int, error) {
	return c.Resp.Write(p)
}

// WriteString writes a body string through the framework's commit path.
func (c *Context) WriteString(s string) (int, error) {
	return c.Resp.WriteString(s)
}

// Flush implements http.Flusher, discarding write errors.
func (c *Context) Flush() {
	c.Resp.Flush()
}

// FlushError writes any pending response and flushes the underlying writer.
//
//	err := c.FlushError()
func (c *Context) FlushError() error {
	return c.Resp.FlushError()
}

// Header returns the active header map, the same map before and after commit.
func (r *Response) Header() http.Header {
	return r.header
}

// StatusCode returns the current response status. The default is 200.
//
//	code := c.Resp.StatusCode()
func (r *Response) StatusCode() int {
	if r.pending.status != 0 {
		return r.pending.status
	}

	return http.StatusOK
}

// Committed reports whether the response has been committed.
//
//	committed := c.Resp.Committed()
func (r *Response) Committed() bool {
	return r.phase == phaseCommitted
}

// Size returns the number of body bytes written to the response.
//
//	size := c.Resp.Size()
func (r *Response) Size() int64 {
	return r.size
}

// WriteHeader commits the response with the given status.
// The first call wins.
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

// Write writes bytes to the response body.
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

// FlushError writes any pending response and flushes the underlying writer.
//
//	err := c.Resp.FlushError()
func (r *Response) FlushError() error {
	if !r.Committed() {
		if err := r.write(); err != nil {
			return err
		}
	}

	return http.NewResponseController(r.writer).Flush()
}

// Status stages a status for the reply without committing.
//
//	return c.JSON(user).Status(http.StatusCreated)
func (r *reply) Status(status int) *reply {
	if r.err == nil {
		r.response.stageStatus(status)
	}

	return r
}

// Header sets a response header and marks it as user-owned.
// User-owned headers survive response replacement, even when the value equals a generated default.
//
//	return c.Text("ok").Header("X-Version", "1")
func (r *reply) Header(key, value string) *reply {
	if r.err == nil {
		r.response.header.Set(key, value)
		r.response.takeOwnership(key)
	}

	return r
}

// WithoutHeader deletes the given headers from the response header map.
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

// Cookie appends a Set-Cookie header to the reply.
//
//	return c.JSON(user).Cookie(cookie)
func (r *reply) Cookie(cookie *http.Cookie) *reply {
	if r.err == nil {
		http.SetCookie(r.response, cookie)
	}

	return r
}

// Error returns the reply error message, or "" when there is none.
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

// serveFile lets net/http resolve HEAD, range and conditional requests against files.
func (c *Context) serveFile(files fs.FS, name string) {
	http.ServeFileFS(&c.Resp, c.Req.raw, files, name)
}

// stageStatus records status unless the reply is terminal or committed.
func (r *Response) stageStatus(status int) {
	checkStatus(status)
	if r.Committed() {
		return
	}
	r.pending.status = status
}

// set activates next, preserving any staged status and retracting previous defaults.
func (r *Response) set(next responseData) *reply {
	if r.Committed() {
		return &reply{err: ErrResponseCommitted}
	}

	status := r.pending.status
	if r.phase != phasePending || status != http.StatusMethodNotAllowed {
		r.retractDefaults()
	}
	if status != 0 && r.phase != phaseReply {
		next.status = status
	}

	r.pending = next
	r.phase = phaseReply
	r.applyDefaults()
	r.result.response = r
	return &r.result
}

// reset discards reply metadata before error rendering or fallback.
// Defaults staged before the first reply survive only when keepStaged is true.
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

// prepareError applies a mapped status or resolves one from the error chain.
func (r *Response) prepareError(err error, code int) error {
	if r.Committed() {
		return ErrResponseCommitted
	}

	if code == 0 {
		code = statusOf(err)
	}
	r.reset(true)
	r.pending.status = code
	r.result.response = r
	return nil
}

// resetFallback clears reply and staged-header state before an internal fallback.
func (r *Response) resetFallback() {
	r.reset(false)
	r.result = reply{response: r}
}

// setFallback installs the internal 500 reply used when error handling fails.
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
	pending := &r.pending
	if bodyAllowed(r.StatusCode()) {
		switch {
		case pending.isFile:
			r.ctx.serveFile(pending.files, pending.file)
		case pending.produce != nil && !r.head:
			// A producer may flush before its first write.
			produce := pending.produce
			pending.produce = nil
			if err := produce(r.ctx); err != nil {
				return err
			}
		case pending.text != "" || len(pending.body) != 0:
			if r.head {
				if _, ok := r.header["Content-Length"]; !ok {
					r.header.Set("Content-Length", strconv.Itoa(len(pending.text)+len(pending.body)))
				}
			}
			_, err := r.writeData(pending.body, pending.text)
			return err
		}
	}

	r.commitPending(r.StatusCode())
	return nil
}

// writeData commits the pending response and writes bytes to the underlying writer.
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

// commitPending commits the response with status if it is not committed yet.
func (r *Response) commitPending(status int) {
	if !r.Committed() {
		r.commit(status)
	}
}

// commit forwards the final status and validated headers to the underlying writer.
func (r *Response) commit(status int) {
	r.pending.status = status
	validateHeaders(r.header, status)
	r.defaults = 0
	r.allow = ""
	r.phase = phaseCommitted
	r.writer.WriteHeader(status)
}

// applyDefaults fills absent defaults and records them for later retraction.
func (r *Response) applyDefaults() {
	r.setDefault(defaultContentType, "Content-Type", r.pending.contentType)
	r.setDefault(defaultLocation, "Location", r.pending.location)
	r.setDefault(defaultDisposition, "Content-Disposition", r.pending.disposition)
}

// setDefault fills an absent generated header and records its ownership.
func (r *Response) setDefault(flag uint8, key, value string) {
	if value == "" {
		return
	}
	if _, exists := r.header[key]; exists {
		return
	}

	r.header[key] = []string{value}
	r.defaults |= flag
}

// stageAllow stages Allow as a generated default so a replacement can retract it.
func (r *Response) stageAllow(allow string) {
	if _, exists := r.header["Allow"]; exists {
		return
	}

	r.header["Allow"] = []string{allow}
	r.allow = allow
	r.defaults |= defaultAllow
}

// retractDefaults removes unchanged generated defaults; user-owned headers survive.
func (r *Response) retractDefaults() {
	r.retractDefault(defaultContentType, "Content-Type", r.pending.contentType)
	r.retractDefault(defaultLocation, "Location", r.pending.location)
	r.retractDefault(defaultDisposition, "Content-Disposition", r.pending.disposition)
	r.retractDefault(defaultAllow, "Allow", r.allow)
	r.defaults = 0
	r.allow = ""
}

// retractDefault removes a generated header if its value was not changed by the user.
func (r *Response) retractDefault(flag uint8, key, value string) {
	if r.defaults&flag == 0 {
		return
	}
	if values, ok := r.header[key]; ok && len(values) == 1 && values[0] == value {
		delete(r.header, key)
	}
}

// takeOwnership stops a generated default from being retracted later.
func (r *Response) takeOwnership(key string) {
	switch http.CanonicalHeaderKey(key) {
	case "Content-Type":
		r.defaults &^= defaultContentType
	case "Location":
		r.defaults &^= defaultLocation
	case "Content-Disposition":
		r.defaults &^= defaultDisposition
	case "Allow":
		r.defaults &^= defaultAllow
	}
}

// validateHeaders enforces net/http header invariants before commit.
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

// checkStatus panics unless status is a valid final response status.
func checkStatus(status int) {
	if status < 200 || status > 599 {
		panic("rest: invalid final response status")
	}
}

// bodyAllowed reports whether status permits a response body.
func bodyAllowed(status int) bool {
	return status != http.StatusNoContent &&
		status != http.StatusResetContent &&
		status != http.StatusNotModified
}
