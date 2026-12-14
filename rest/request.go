package rest

import (
	"context"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
)

// Request is the public view of one incoming request. It embeds the standard
// library request, so URL, Body and Pattern are available directly. Do not copy
// it or retain it after the handler returns.
type Request struct {
	*http.Request

	kernel *Kernel
}

// IPResolver resolves a client address. Forwarded headers require a trusted
// proxy policy implemented by the resolver.
type IPResolver func(*http.Request) string

// Context returns the standard context of the current request.
func (r *Request) Context() context.Context { return r.Request.Context() }

// WithContext replaces the standard context of the current request, keeping
// every other request field.
func (r *Request) WithContext(ctx context.Context) {
	r.Request = r.Request.WithContext(ctx)
}

// Method returns the request method.
func (r *Request) Method() string { return r.Request.Method }

// Path returns the decoded URL path.
func (r *Request) Path() string { return r.Request.URL.Path }

// Host returns the request host.
func (r *Request) Host() string { return r.Request.Host }

// Scheme returns http or https based on TLS.
func (r *Request) Scheme() string {
	if r.Request.TLS != nil {
		return "https"
	}

	return "http"
}

// Param returns the value of a path parameter.
func (r *Request) Param(name string) string { return r.Request.PathValue(name) }

// Header returns the first value of a request header.
func (r *Request) Header(name string) string { return r.Request.Header.Get(name) }

// Query is a convenience accessor. QueryValues and BindQuery report malformed
// query encoding instead of accepting a partial query result.
func (r *Request) Query(name string) string { return r.Request.URL.Query().Get(name) }

// QueryValues returns the parsed query string, reporting malformed encoding.
func (r *Request) QueryValues() (url.Values, error) {
	values, err := url.ParseQuery(r.Request.URL.RawQuery)
	if err != nil {
		return nil, bindError(err)
	}

	return values, nil
}

// Cookie returns the named request cookie.
func (r *Request) Cookie(name string) (*http.Cookie, error) {
	return r.Request.Cookie(name)
}

// ClientIP returns the client address, using the IPResolver when configured.
// Forwarded headers are trusted only by the resolver.
func (r *Request) ClientIP() string {
	if resolve := r.kernel.ipResolver; resolve != nil {
		return resolve(r.Request)
	}

	host, _, err := net.SplitHostPort(r.Request.RemoteAddr)
	if err != nil {
		return r.Request.RemoteAddr
	}

	return host
}

// FormValue reads a body field, excluding query parameters.
func (r *Request) FormValue(name string) (string, error) {
	values, err := r.formValues()
	if err != nil {
		return "", err
	}

	return values.Get(name), nil
}

// FormFile opens an upload. The caller must close the returned file.
func (r *Request) FormFile(name string) (multipart.File, *multipart.FileHeader, error) {
	if _, err := r.formValues(); err != nil {
		return nil, nil, err
	}

	file, header, err := r.Request.FormFile(name)
	if err != nil {
		return nil, nil, bindError(err)
	}

	return file, header, nil
}
