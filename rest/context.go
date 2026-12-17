package rest

import (
	"io/fs"
	"net/http"
	"sync"
)

type Context struct {
	Response
	Req Request

	route    string
	renderer Renderer
	files    fs.FS
	business any
}

func (c *Context) Route() string {
	return c.route
}

func (c *Context) Files() fs.FS {
	return c.files
}

func (c *Context) Business() any {
	return c.business
}

var contexts = sync.Pool{New: func() any { return new(Context) }}

func (m *Mux) acquire(r *http.Request, w http.ResponseWriter, limits Limits) *Context {
	c := contexts.Get().(*Context)
	c.Req = Request{
		raw:                       r,
		limits:                    limits,
		multipartMemory:           m.config.MultipartMemory,
		disallowUnknownJSONFields: m.config.DisallowUnknownJSONFields,
		ipResolver:                m.ipResolver,
		bodyTimeout:               m.config.BodyTimeout,
	}

	if c.Req.bodyTimeout > 0 {
		c.Req.controller = http.NewResponseController(w)
	}
	c.Response.writer = w
	c.Response.head = r.Method == http.MethodHead
	c.Response.ctx = c
	c.renderer = m.renderer
	c.files = m.files
	c.business = m.business

	return c
}

func (c *Context) release() {
	if raw := c.Req.raw; raw != nil && raw.MultipartForm != nil {
		_ = raw.MultipartForm.RemoveAll()
		raw.MultipartForm = nil
	}

	c.Req.clearReadDeadline()

	*c = Context{}
	contexts.Put(c)
}
