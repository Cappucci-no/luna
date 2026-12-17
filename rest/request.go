package rest

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

type Request struct {
	raw *http.Request

	limits                    Limits
	multipartMemory           int64
	disallowUnknownJSONFields bool
	ipResolver                IPResolver

	controller    *http.ResponseController
	bodyTimeout   time.Duration
	deadlineArmed bool

	query      url.Values
	queryState inputState

	formBody  Form
	formState inputState
}

type inputState struct {
	done bool
	err  error
}

func (r *Request) Context() context.Context {
	return r.raw.Context()
}

func (r *Request) SetContext(ctx context.Context) {
	r.raw = r.raw.WithContext(ctx)
}

func (r *Request) Method() string { return r.raw.Method }

func (r *Request) Path() string { return r.raw.URL.Path }

func (r *Request) Host() string { return r.raw.Host }

func (r *Request) Scheme() string {
	if r.raw.TLS != nil {
		return "https"
	}

	return "http"
}

func (r *Request) Param(name string) string { return r.raw.PathValue(name) }

func (r *Request) Header(name string) string { return r.raw.Header.Get(name) }

func (r *Request) HeaderValues(name string) []string { return r.raw.Header.Values(name) }

func (r *Request) Body() io.Reader {
	r.armReadDeadline()

	return r.raw.Body
}

func (r *Request) armReadDeadline() {
	if r.deadlineArmed || r.bodyTimeout <= 0 {
		return
	}

	r.deadlineArmed = true
	_ = r.controller.SetReadDeadline(time.Now().Add(r.bodyTimeout))
}

func (r *Request) clearReadDeadline() {
	if !r.deadlineArmed {
		return
	}

	_ = r.controller.SetReadDeadline(time.Time{})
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
	remote := r.raw.RemoteAddr
	if r.ipResolver != nil {
		return r.ipResolver(remote)
	}

	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return remote
	}

	return host
}
