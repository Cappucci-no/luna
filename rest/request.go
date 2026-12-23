package rest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

// ErrBodyNotReady is returned when middleware tries to consume a request body
// before the dispatcher has matched a route and applied its limits.
var ErrBodyNotReady = errors.New("rest: request body is not available before route dispatch")

type Request struct {
	raw *http.Request
	id  string

	limits                    Limits
	multipartMemory           int64
	disallowUnknownJSONFields bool
	proxies                   Proxies

	deadlineWriter http.ResponseWriter
	bodyTimeout    time.Duration
	deadlineArmed  bool
	bodyArmed      bool

	query      url.Values
	queryState inputState

	formBody  Form
	formState inputState
}

type inputState struct {
	done bool
	err  error
}

// Context returns the request context.
//
//	ctx := c.Req.Context()
func (r *Request) Context() context.Context {
	return r.raw.Context()
}

// SetContext replaces the request context while keeping the active request ID.
// It panics if ctx is nil, matching http.Request.WithContext.
//
//	c.Req.SetContext(ctx)
func (r *Request) SetContext(ctx context.Context) {
	if r.id != "" && RequestID(ctx) != r.id {
		ctx = withRequestID(ctx, r.id)
	}
	r.raw = r.raw.WithContext(ctx)
}

// ID returns the active request ID or an empty string when disabled.
//
//	id := c.Req.ID()
func (r *Request) ID() string {
	return r.id
}

// SetID sets the active request ID and carries it on the request context.
//
//	c.Req.SetID(id)
func (r *Request) SetID(id string) {
	r.id = id
	r.raw = r.raw.WithContext(withRequestID(r.Context(), id))
}

func (r *Request) Method() string {
	return r.raw.Method
}

func (r *Request) Path() string {
	return r.raw.URL.Path
}

func (r *Request) Host() string {
	return r.raw.Host
}

func (r *Request) Scheme() string {
	if r.raw.TLS != nil {
		return "https"
	}
	return "http"
}

func (r *Request) Param(name string) string {
	return r.raw.PathValue(name)
}

func (r *Request) Header(name string) string {
	return r.raw.Header.Get(name)
}

func (r *Request) HeaderValues(name string) []string {
	return r.raw.Header.Values(name)
}

func (r *Request) Body() io.Reader {
	if !r.bodyArmed {
		return errorReader{err: ErrBodyNotReady}
	}

	r.armReadDeadline()

	return r.raw.Body
}

func (r *Request) armReadDeadline() {
	if r.deadlineArmed || r.bodyTimeout <= 0 {
		return
	}

	r.deadlineArmed = true
	_ = http.NewResponseController(r.deadlineWriter).SetReadDeadline(time.Now().Add(r.bodyTimeout))
}

func (r *Request) clearReadDeadline() {
	if !r.deadlineArmed {
		return
	}

	_ = http.NewResponseController(r.deadlineWriter).SetReadDeadline(time.Time{})
}

func (r *Request) QueryValues() (url.Values, error) {
	if !r.queryState.done {
		r.query, r.queryState.err = url.ParseQuery(r.raw.URL.RawQuery)
		if r.queryState.err != nil {
			r.queryState.err = bindError(r.queryState.err)
		}
		r.queryState.done = true
	}

	return r.query, r.queryState.err
}

func (r *Request) Query(name string) string {
	values, err := r.QueryValues()
	if err != nil {
		return ""
	}

	return values.Get(name)
}

func (r *Request) Cookie(name string) (*http.Cookie, error) {
	return r.raw.Cookie(name)
}

func (r *Request) ClientIP() string {
	return r.proxies.clientIP(r.raw)
}

type errorReader struct {
	err error
}

func (r errorReader) Read([]byte) (int, error) {
	return 0, r.err
}

// applyPolicy merges request limits and installs the route timeout. It is
// called only after ServeMux has selected a route (or a miss is final).
func (c *Context) applyPolicy(limits Limits, timeout time.Duration) {
	c.Req.limits = limits

	if !c.Req.bodyArmed {
		c.Req.bodyArmed = true
		if limit := limits.Body; limit > 0 && c.Req.raw.Body != nil && c.Req.raw.Body != http.NoBody {
			c.Req.raw.Body = http.MaxBytesReader(c, c.Req.raw.Body, limit)
		}
	}

	if timeout > 0 && c.cancel == nil {
		ctx, cancel := context.WithTimeout(c.Req.Context(), timeout)
		c.Req.SetContext(ctx)
		c.cancel = cancel
	}
}
