package rest

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Request is the public view of one incoming request. It reads the standard
// *http.Request and parses the query and form lazily on first use. A Request is
// owned by one handler goroutine: do not use it concurrently, copy it, or retain
// it after the handler returns.
type Request struct {
	raw  *http.Request
	deps *deps

	// limits are the effective limits for this request: Config.Limits overridden
	// by the matched route.
	limits Limits

	// ctx replaces the request context once middleware derives one.
	ctx context.Context

	// controller sets the read deadline of the connection that carries the request,
	// and bodyTimeout is the deadline it arms on the first body read. A request
	// whose body nobody reads never arms it, so it costs nothing.
	controller    *http.ResponseController
	bodyTimeout   time.Duration
	deadlineArmed bool

	query      url.Values
	queryState inputState

	formBody  Form
	formState inputState
}

// inputState tracks a lazily parsed input.
type inputState struct {
	done bool
	err  error
}

// Context returns the standard context of the current request. It is the request's
// own context until middleware replaces it with SetContext.
func (r *Request) Context() context.Context {
	if r.ctx != nil {
		return r.ctx
	}

	return r.raw.Context()
}

// SetContext replaces the context Context returns, so middleware can attach
// request-scoped values: package log stores its attributes there, and the records
// the framework writes for a failed handler or a recovered panic read them too.
// Derive the new context from Context so the request's cancellation still applies.
// A nil context is ignored.
func (r *Request) SetContext(ctx context.Context) {
	if ctx == nil {
		return
	}

	r.ctx = ctx
}

// Method returns the request method.
func (r *Request) Method() string { return r.raw.Method }

// Path returns the decoded URL path.
func (r *Request) Path() string { return r.raw.URL.Path }

// Host returns the request host.
func (r *Request) Host() string { return r.raw.Host }

// Scheme returns http or https.
func (r *Request) Scheme() string {
	if r.raw.TLS != nil {
		return "https"
	}

	return "http"
}

// Param returns the value of a path parameter ServeMux captured for the route.
func (r *Request) Param(name string) string { return r.raw.PathValue(name) }

// Header returns the first value of a request header.
func (r *Request) Header(name string) string { return r.raw.Header.Get(name) }

// HeaderValues returns every value of a request header.
func (r *Request) HeaderValues(name string) []string { return r.raw.Header.Values(name) }

// Body returns the request body for reading and arms the body read deadline that
// Config.BodyTimeout asks for. The Mux applies Limits.Body at the request boundary;
// this view does not wrap the reader again. A handler that reads r through
// WrapHandler instead does not arm the deadline.
func (r *Request) Body() io.Reader {
	r.armReadDeadline()

	return r.raw.Body
}

// armReadDeadline installs the body read deadline once per request. It is called
// from the places that read the body, so a request that carries none never sets it.
func (r *Request) armReadDeadline() {
	if r.deadlineArmed || r.bodyTimeout <= 0 {
		return
	}

	r.deadlineArmed = true
	_ = r.controller.SetReadDeadline(time.Now().Add(r.bodyTimeout))
}

// clearReadDeadline removes a deadline the request armed, so the connection keeps
// no inherited deadline when the server reuses it.
func (r *Request) clearReadDeadline() {
	if !r.deadlineArmed {
		return
	}

	_ = r.controller.SetReadDeadline(time.Time{})
}

// QueryValues returns the parsed query string, reporting malformed encoding. The
// result is cached for reuse.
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

// Query is a convenience accessor over QueryValues.
func (r *Request) Query(name string) string {
	values, err := r.QueryValues()
	if err != nil {
		return ""
	}

	return values.Get(name)
}

// Cookie returns the named request cookie.
func (r *Request) Cookie(name string) (*http.Cookie, error) {
	return r.raw.Cookie(name)
}

// ClientIP returns the client address, using the configured resolver when set.
func (r *Request) ClientIP() string {
	remote := r.raw.RemoteAddr
	if r.deps.settings.ipResolver != nil {
		return r.deps.settings.ipResolver(remote)
	}

	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return remote
	}

	return host
}
