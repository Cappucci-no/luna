package fast

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"

	"github.com/valyala/fasthttp"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

// reader adapts *fasthttp.RequestCtx to engine.RequestReader. Path reports the
// decoded path used by the request view; routing keeps escaped segment boundaries.
type reader struct {
	ctx    *fasthttp.RequestCtx
	params []param
	method string
	path   string
	state  *dispatchState
}

// Context returns the request context. *fasthttp.RequestCtx implements
// context.Context, so no extra allocation is needed.
func (r reader) Context() context.Context { return r.ctx }
func (r reader) Method() string           { return r.method }
func (r reader) Path() string             { return r.path }
func (r reader) Host() string             { return string(r.ctx.Host()) }
func (r reader) RawQuery() string         { return string(r.ctx.URI().QueryString()) }
func (r reader) RemoteAddr() string       { return r.ctx.RemoteAddr().String() }
func (r reader) Header(key string) string { return string(r.ctx.Request.Header.Peek(key)) }
func (r reader) Body() io.Reader          { return bytes.NewReader(r.ctx.Request.Body()) }

// HeaderValues returns every value of a request header.
func (r reader) HeaderValues(key string) []string {
	values := r.ctx.Request.Header.PeekAll(key)
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, string(value))
	}

	return result
}

// Param returns a path parameter captured by the routing tree.
func (r reader) Param(name string) string {
	for _, captured := range r.params {
		if captured.name == name {
			return captured.value
		}
	}

	return ""
}

// Scheme reports http or https.
func (r reader) Scheme() string {
	if r.ctx.IsTLS() {
		return "https"
	}

	return "http"
}

// ParseForm implements engine.FormParser on the body that fasthttp already
// bounded. Multipart parsing uses the REST MultipartMemory threshold directly;
// parsed forms are removed when dispatch releases the request.
func (r reader) ParseForm(maxMemory int64) (engine.Form, error) {
	contentType := string(r.ctx.Request.Header.ContentType())
	if contentType != "" {
		mediaType, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			return engine.Form{}, err
		}

		if mediaType == "multipart/form-data" {
			boundary := params["boundary"]
			if boundary == "" {
				return engine.Form{}, http.ErrMissingBoundary
			}

			var body io.Reader
			if r.ctx.Request.IsBodyStream() {
				body = r.ctx.Request.BodyStream()
			} else {
				body = bytes.NewReader(r.ctx.Request.Body())
			}

			form, err := multipart.NewReader(body, boundary).ReadForm(maxMemory)
			if form != nil && r.state != nil {
				r.state.multipartForms = append(r.state.multipartForms, form)
			}
			if err != nil {
				return engine.Form{}, err
			}

			return engine.Form{Values: url.Values(form.Value), Files: form.File}, nil
		}
	}

	values := make(url.Values)
	r.ctx.PostArgs().VisitAll(func(key, value []byte) {
		values.Add(string(key), string(value))
	})

	return engine.Form{Values: values}, nil
}

// writer adapts *fasthttp.RequestCtx to engine.ResponseWriter.
type writer struct {
	ctx   *fasthttp.RequestCtx
	state *dispatchState
}

func (w writer) SetHeader(key, value string) { w.ctx.Response.Header.Set(key, value) }
func (w writer) AddHeader(key, value string) { w.ctx.Response.Header.Add(key, value) }
func (w writer) DelHeader(key string)        { w.ctx.Response.Header.Del(key) }
func (w writer) WriteHeader(status int) {
	if w.state != nil {
		w.state.wrote = true
	}
	w.ctx.SetStatusCode(status)
}
func (w writer) Write(data []byte) (int, error) {
	if w.state != nil {
		w.state.wrote = true
	}

	return w.ctx.Write(data)
}

// request builds the synthetic net/http request used by native capabilities.
// fasthttp has already buffered the body, so a snapshot reader is sufficient.
func (w writer) request(c *rest.Context) *http.Request {
	body := w.ctx.Request.Body()
	request := &http.Request{
		Method:     string(w.ctx.Method()),
		URL:        &url.URL{Path: c.Req.Path(), RawQuery: string(w.ctx.URI().QueryString())},
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(body)),
		Host:       string(w.ctx.Host()),
		RequestURI: string(w.ctx.RequestURI()),
		RemoteAddr: w.ctx.RemoteAddr().String(),
	}
	w.ctx.Request.Header.VisitAll(func(key, value []byte) {
		request.Header.Add(string(key), string(value))
	})

	return request
}

// ServeFile implements rest.FileServer through net/http's file serving on the
// core Response adapter, so conditional requests, ranges, HEAD, fs.FS and the
// response state machine behave identically to the native engine.
func (w writer) ServeFile(c *rest.Context, name string) error {
	if c.Committed() {
		return rest.ErrResponseCommitted
	}

	target := c.Response.HTTPWriter()
	if files := c.Files(); files != nil {
		http.ServeFileFS(target, w.request(c), files, name)
	} else {
		http.ServeFile(target, w.request(c), name)
	}

	if !c.Committed() {
		c.Response.WriteHeader(http.StatusOK)
	}

	return nil
}

// ServeHTTP implements rest.HandlerRunner through the same constrained Response
// adapter. A handler that finishes without writing still produces a committed
// 200 reply.
func (w writer) ServeHTTP(c *rest.Context, handler http.Handler) error {
	if c.Committed() {
		return rest.ErrResponseCommitted
	}

	handler.ServeHTTP(c.Response.HTTPWriter(), w.request(c))

	if !c.Committed() {
		c.Response.WriteHeader(http.StatusOK)
	}

	return nil
}

var (
	_ engine.RequestReader  = reader{}
	_ engine.ResponseWriter = writer{}
	_ engine.FormParser     = reader{}
	_ engine.BodyLimiter    = (*Engine)(nil)
	_ rest.FileServer       = writer{}
	_ rest.HandlerRunner    = writer{}
	_ engine.Engine         = (*Engine)(nil)
)
