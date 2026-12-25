package rest

import (
	"context"
	"io"
	"net/http"
	"net/url"
)

type (
	// A Request provides access to the incoming HTTP request.
	Request struct {
		raw *http.Request

		writer  http.ResponseWriter
		proxies proxies

		query      url.Values
		queryState inputState

		formBody  Form
		formState inputState
	}

	// inputState records the one-time parse result of a request input.
	inputState struct {
		done bool
		err  error
	}
)

// Context returns the request context.
//
//	ctx := c.Req.Context()
func (r *Request) Context() context.Context {
	return r.raw.Context()
}

// SetContext replaces the request context.
// It panics if ctx is nil, matching http.Request.WithContext.
//
//	c.Req.SetContext(ctx)
func (r *Request) SetContext(ctx context.Context) {
	r.raw = r.raw.WithContext(ctx)
}

// Method returns the HTTP method.
//
//	method := c.Req.Method()
func (r *Request) Method() string {
	return r.raw.Method
}

// Path returns the URL path.
//
//	path := c.Req.Path()
func (r *Request) Path() string {
	return r.raw.URL.Path
}

// Host returns the request host.
//
//	host := c.Req.Host()
func (r *Request) Host() string {
	return r.raw.Host
}

// Scheme returns "https" for TLS requests and "http" otherwise.
//
//	scheme := c.Req.Scheme()
func (r *Request) Scheme() string {
	if r.raw.TLS != nil {
		return "https"
	}

	return "http"
}

// Param returns the path parameter with the given name.
//
//	id := c.Req.Param("id")
func (r *Request) Param(name string) string {
	return r.raw.PathValue(name)
}

// Header returns the first value for the named header.
//
//	contentType := c.Req.Header("Content-Type")
func (r *Request) Header(name string) string {
	return r.raw.Header.Get(name)
}

// HeaderValues returns all values for the named header.
//
//	encodings := c.Req.HeaderValues("Accept-Encoding")
func (r *Request) HeaderValues(name string) []string {
	return r.raw.Header.Values(name)
}

// Body returns the request body reader.
//
//	body := c.Req.Body()
func (r *Request) Body() io.Reader {
	return r.raw.Body
}

// LimitBody caps the bytes read from the request body. Reading beyond the
// limit returns a binding error with status 413.
//
//	c.Req.LimitBody(10 << 20)
func (r *Request) LimitBody(maxBytes int64) {
	if r.raw.Body == nil || r.raw.Body == http.NoBody {
		return
	}
	r.raw.Body = http.MaxBytesReader(r.writer, r.raw.Body, maxBytes)
}

// QueryValues returns the parsed query parameters.
// It returns a binding error when the query string is malformed.
//
//	values, err := c.Req.QueryValues()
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

// Query returns the first query value for name, or "" when absent or malformed.
//
//	id := c.Req.Query("id")
func (r *Request) Query(name string) string {
	values, err := r.QueryValues()
	if err != nil {
		return ""
	}

	return values.Get(name)
}

// Cookie returns the named request cookie.
//
//	session, err := c.Req.Cookie("session")
func (r *Request) Cookie(name string) (*http.Cookie, error) {
	return r.raw.Cookie(name)
}

// ClientIP returns the client address resolved from RemoteAddr and trusted forwarding headers.
//
//	ip := c.Req.ClientIP()
func (r *Request) ClientIP() string {
	return r.proxies.clientIP(r.raw)
}
