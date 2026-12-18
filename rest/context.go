package rest

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"

	"github.com/Cappucci-no/luna/internal/requestid"
)

var contexts = sync.Pool{New: func() any { return new(Context) }}

// A Context holds the state of an HTTP request and response.
// It must not be retained after the request has been handled.
type Context struct {
	Response
	Req Request

	kernel *Kernel
	probe  probe
	cancel context.CancelFunc
}

func (c *Context) Route() string {
	if c.probe.matched == nil {
		return ""
	}

	return c.probe.matched.route.pattern.Path
}

func (c *Context) Files() fs.FS {
	if c.kernel == nil {
		return nil
	}

	return c.kernel.Files
}

// Logger returns the logger configured on the request's kernel.
//
//	logger := c.Logger()
func (c *Context) Logger() *slog.Logger {
	if c.kernel == nil {
		return slog.Default()
	}

	return c.kernel.logger()
}

func (c *Context) release() {
	if c.cancel != nil {
		c.cancel()
	}

	if raw := c.Req.raw; raw != nil && raw.MultipartForm != nil {
		_ = raw.MultipartForm.RemoveAll()
		raw.MultipartForm = nil
	}

	c.Req.clearReadDeadline()

	header := c.probe.header
	clear(header)
	*c = Context{probe: probe{header: header}}
	contexts.Put(c)
}

func (k *Kernel) acquire(r *http.Request, w http.ResponseWriter) *Context {
	c := contexts.Get().(*Context)
	config := k.config()
	var id string
	if config.RequestID {
		id = requestID(r.Header)
		r = r.WithContext(requestid.With(r.Context(), id))
	}
	c.Req = Request{
		raw:                       r,
		id:                        id,
		limits:                    config.Limits,
		multipartMemory:           config.MultipartMemory,
		disallowUnknownJSONFields: config.DisallowUnknownJSONFields,
		proxies:                   k.Proxies,
		bodyTimeout:               config.BodyTimeout,
	}

	if c.Req.bodyTimeout > 0 {
		c.Req.deadlineWriter = w
	}
	c.Response.writer = w
	c.Response.head = r.Method == http.MethodHead
	c.Response.ctx = c
	c.kernel = k

	return c
}
