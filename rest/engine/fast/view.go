package fast

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/valyala/fasthttp"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

// reader adapts *fasthttp.RequestCtx to engine.RequestReader. fasthttp has
// already decoded and normalized the path, so Path reports the routing path.
type reader struct {
	ctx    *fasthttp.RequestCtx
	params []param
}

// Context returns the request context. *fasthttp.RequestCtx implements
// context.Context, so no extra allocation is needed.
func (r reader) Context() context.Context { return r.ctx }
func (r reader) Method() string           { return string(r.ctx.Method()) }
func (r reader) Path() string             { return string(r.ctx.URI().Path()) }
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

// ParseForm implements engine.FormParser. fasthttp owns its multipart memory
// budget, so maxMemory only applies to engines built on net/http. maxBytes is
// checked against the buffered request body before any parsing, since fasthttp
// has already read it; an oversized body reports *http.MaxBytesError (413
// through the binder). A urlencoded body reports ErrNoMultipartForm; PostArgs
// still feeds the binding.
func (r reader) ParseForm(maxBytes, _ int64) (engine.Form, error) {
	if maxBytes > 0 && int64(len(r.ctx.Request.Body())) > maxBytes {
		return engine.Form{}, &http.MaxBytesError{Limit: maxBytes}
	}

	form, err := r.ctx.MultipartForm()
	if err != nil && !errors.Is(err, fasthttp.ErrNoMultipartForm) {
		return engine.Form{}, err
	}

	if form == nil || (len(form.Value) == 0 && len(form.File) == 0) {
		values := make(url.Values)
		r.ctx.PostArgs().VisitAll(func(key, value []byte) {
			values.Add(string(key), string(value))
		})

		return engine.Form{Values: values}, nil
	}

	return engine.Form{Values: url.Values(form.Value), Files: form.File}, nil
}

// writer adapts *fasthttp.RequestCtx to engine.ResponseWriter.
type writer struct {
	ctx *fasthttp.RequestCtx
}

func (w writer) SetHeader(key, value string) { w.ctx.Response.Header.Set(key, value) }
func (w writer) AddHeader(key, value string) { w.ctx.Response.Header.Add(key, value) }
func (w writer) DelHeader(key string)        { w.ctx.Response.Header.Del(key) }
func (w writer) WriteHeader(status int)      { w.ctx.SetStatusCode(status) }
func (w writer) Write(data []byte) (int, error) {
	return w.ctx.Write(data)
}

// ServeFile implements rest.FileServer for OS paths. fasthttp serves files by
// path, so an fs.FS reply reports rest.ErrNotSupported instead.
func (w writer) ServeFile(c *rest.Context, name string) error {
	if c.Committed() {
		return rest.ErrResponseCommitted
	}

	if c.Files() != nil {
		return unsupported("file serving from fs.FS on fasthttp")
	}

	c.Response.PublishHeaders()

	fasthttp.ServeFile(w.ctx, name)
	c.Response.Commit(w.ctx.Response.StatusCode(), int64(len(w.ctx.Response.Body())))

	return nil
}

// unsupported wraps rest.ErrNotSupported with the missing capability.
func unsupported(capability string) error {
	return fmt.Errorf("%w: %s", rest.ErrNotSupported, capability)
}

var (
	_ engine.RequestReader  = reader{}
	_ engine.ResponseWriter = writer{}
	_ engine.FormParser     = reader{}
	_ engine.BodyLimiter    = (*Engine)(nil)
	_ rest.FileServer       = writer{}
	_ engine.Engine         = (*Engine)(nil)
)
