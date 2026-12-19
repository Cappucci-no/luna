package rest

import (
	"errors"
	"io"
	"net/http"
	"strconv"
)

var (
	ErrResponseCommitted  = errors.New("rest: response already committed")
	ErrResponseFinalizing = errors.New("rest: response is finalizing")
)

type Response struct {
	ctx *Context

	writer http.ResponseWriter

	pending    reply
	finalizers []func(*Response)

	status int
	size   int64
	head   bool
	phase  responsePhase

	producing bool
}

type reply struct {
	status      int
	contentType string
	location    string
	disposition string

	body    []byte
	text    string
	produce func(*Context) error
}

type responsePhase uint8

const (
	phasePending responsePhase = iota
	phaseError                 // The resolved status alone does not constitute a reply.
	phaseFinalizing
	phaseFinalized
	phaseCommitted
)

func (r *Response) Status(code int) *Response {
	switch r.phase {
	case phaseCommitted:
		return r
	case phaseFinalizing, phaseFinalized:
		panic("rest: cannot change status during finalization")
	}

	checkStatus(code)
	r.phase = phasePending
	r.status = code
	return r
}

func (r *Response) StatusCode() int {
	if r.status != 0 {
		return r.status
	}
	if r.pending.status != 0 {
		return r.pending.status
	}

	return http.StatusOK
}

func (r *Response) Header(name, value string) *Response {
	if !r.Committed() {
		r.writer.Header().Set(name, value)
	}
	return r
}

func (r *Response) Cookie(cookie *http.Cookie) *Response {
	if cookie != nil && !r.Committed() {
		if value := cookie.String(); value != "" {
			r.writer.Header().Add("Set-Cookie", value)
		}
	}
	return r
}

func (r *Response) Committed() bool {
	return r.phase == phaseCommitted
}

func (r *Response) Size() int64 {
	return r.size
}

func (r *Response) OnResponse(fn func(*Response)) {
	if fn != nil && (r.phase == phasePending || r.phase == phaseError) {
		r.finalizers = append(r.finalizers, fn)
	}
}

func (r *Response) WriteHeader(status int) {
	r.commit(status)
}

func (r *Response) Write(p []byte) (int, error) {
	return r.writeData(p, "")
}

func (r *Response) WriteString(s string) (int, error) {
	return r.writeData(nil, s)
}

func (r *Response) Flush() error {
	if !r.Committed() {
		if r.producing {
			r.commit(r.StatusCode())
		} else if err := r.write(r.ctx); err != nil {
			return err
		}
	}

	return http.NewResponseController(r.writer).Flush()
}

func (r *Response) HTTPWriter() http.ResponseWriter {
	r.mergeMetadata()
	return httpWriter{response: r}
}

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

	if !bodyAllowed(r.effectiveStatus()) {
		next = reply{
			status:      next.status,
			contentType: next.contentType,
			location:    next.location,
			disposition: next.disposition,
		}
	}

	r.pending = next
	return nil
}

func (r *Response) declared() bool {
	return r.pending.status != 0 || r.status != 0 && r.phase != phaseError
}

// reset discards stale reply metadata before rendering an error.
func (r *Response) reset() {
	r.status = 0
	r.pending = reply{}
	r.phase = phasePending
	r.producing = false
	r.clearEntityHeaders()
}

func (r *Response) resetFallback() {
	r.reset()
	r.finalizers = nil
}

func (r *Response) effectiveStatus() int {
	if r.status != 0 {
		return r.status
	}

	return http.StatusOK
}

func (r *Response) write(c *Context) error {
	status := r.StatusCode()
	pending := r.pending

	if bodyAllowed(status) {
		if pending.produce != nil && !r.head {
			if err := r.produce(c, pending.produce); err != nil {
				return err
			}
		} else if pending.text != "" {
			if r.head && r.writer.Header().Get("Content-Length") == "" {
				r.writer.Header().Set("Content-Length", strconv.Itoa(len(pending.text)))
			}

			_, err := r.WriteString(pending.text)
			return err
		} else if len(pending.body) != 0 {
			if r.head && r.writer.Header().Get("Content-Length") == "" {
				r.writer.Header().Set("Content-Length", strconv.Itoa(len(pending.body)))
			}

			_, err := r.Write(pending.body)
			return err
		}
	}

	if !r.Committed() {
		r.commit(r.StatusCode())
	}
	return nil
}

func (r *Response) writeData(p []byte, s string) (int, error) {
	n := len(p) + len(s)
	status := r.StatusCode()
	if n != 0 && !bodyAllowed(status) {
		return 0, http.ErrBodyNotAllowed
	}

	r.commit(status)
	if n == 0 {
		return 0, nil
	}
	if r.head {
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

func (r *Response) produce(c *Context, fn func(*Context) error) error {
	r.producing = true
	defer func() { r.producing = false }()
	return fn(c)
}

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
	if id := r.ctx.Req.ID(); id != "" && r.writer.Header().Get(RequestIDHeader) == "" {
		r.writer.Header().Set(RequestIDHeader, id)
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

func (r *Response) validate(status int) {
	h := r.writer.Header()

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

func (r *Response) publishMetadata() {
	r.publish("Content-Type", r.pending.contentType)
	r.publish("Location", r.pending.location)
	r.publish("Content-Disposition", r.pending.disposition)
}

func (r *Response) publish(name, value string) {
	if value != "" && r.writer.Header().Get(name) == "" {
		r.writer.Header().Set(name, value)
	}
}

func (r *Response) mergeMetadata() {
	if r.Committed() {
		return
	}

	r.publishMetadata()
	r.pending.contentType, r.pending.location, r.pending.disposition = "", "", ""
}

func (r *Response) clearEntityHeaders() {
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
	switch status {
	case http.StatusNoContent,
		http.StatusResetContent,
		http.StatusNotModified:
		return false
	default:
		return status >= 200
	}
}

type httpWriter struct {
	response *Response
}

func (w httpWriter) Header() http.Header { return w.response.writer.Header() }

func (w httpWriter) WriteHeader(status int) { w.response.WriteHeader(status) }

func (w httpWriter) Write(p []byte) (int, error) { return w.response.Write(p) }

func (w httpWriter) WriteString(s string) (int, error) {
	return w.response.WriteString(s)
}

func (w httpWriter) Flush() { _ = w.response.Flush() }

func (w httpWriter) FlushError() error { return w.response.Flush() }
