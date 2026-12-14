package rest

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
)

// Request is the public view of one incoming request. It reads through the
// engine's RequestReader and parses the query lazily on first use. Do not copy it
// or retain it after the handler returns.
type Request struct {
	reader RequestReader

	cfg Config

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

// Context returns the standard context of the current request.
func (r *Request) Context() context.Context { return r.reader.Context() }

// Method returns the request method.
func (r *Request) Method() string { return r.reader.Method() }

// Path returns the decoded URL path.
func (r *Request) Path() string { return r.reader.Path() }

// Host returns the request host.
func (r *Request) Host() string { return r.reader.Host() }

// Scheme returns http or https.
func (r *Request) Scheme() string { return r.reader.Scheme() }

// Param returns the value of a path parameter the Engine captured for the route.
func (r *Request) Param(name string) string { return r.reader.Param(name) }

// Header returns the first value of a request header.
func (r *Request) Header(name string) string { return r.reader.Header(name) }

// HeaderValues returns every value of a request header.
func (r *Request) HeaderValues(name string) []string { return r.reader.HeaderValues(name) }

// Body returns the request body for reading. When Config.MaxBodyBytes is
// positive, reads beyond it fail with *http.MaxBytesError, which the binder maps
// to 413.
func (r *Request) Body() io.Reader {
	body := r.reader.Body()
	if r.cfg.MaxBodyBytes <= 0 {
		return body
	}

	return &maxBytesReader{reader: body, limit: r.cfg.MaxBodyBytes}
}

// maxBytesReader fails reads past limit with *http.MaxBytesError, matching
// net/http's error type. It allows one byte past the limit so a body of exactly
// limit bytes still reads cleanly.
type maxBytesReader struct {
	reader io.Reader
	limit  int64
	read   int64
}

func (r *maxBytesReader) Read(p []byte) (int, error) {
	if r.read > r.limit {
		return 0, &http.MaxBytesError{Limit: r.limit}
	}

	if room := r.limit - r.read + 1; int64(len(p)) > room {
		p = p[:room]
	}

	n, err := r.reader.Read(p)
	r.read += int64(n)

	if r.read > r.limit {
		return n, &http.MaxBytesError{Limit: r.limit}
	}

	return n, err
}

// QueryValues returns the parsed query string, reporting malformed encoding. The
// result is cached for reuse.
func (r *Request) QueryValues() (url.Values, error) {
	if !r.queryState.done {
		r.query, r.queryState.err = url.ParseQuery(r.reader.RawQuery())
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
	for _, cookie := range r.cookies() {
		if cookie.Name == name {
			return cookie, nil
		}
	}

	return nil, http.ErrNoCookie
}

// cookies parses every request cookie from the Cookie header.
func (r *Request) cookies() []*http.Cookie {
	header := http.Header{"Cookie": r.reader.HeaderValues("Cookie")}

	return (&http.Request{Header: header}).Cookies()
}

// ClientIP returns the client address, using the configured resolver when set.
func (r *Request) ClientIP() string {
	remote := r.reader.RemoteAddr()
	if r.cfg.IPResolver != nil {
		return r.cfg.IPResolver(remote)
	}

	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return remote
	}

	return host
}
