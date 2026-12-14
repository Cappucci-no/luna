package rest

// FileServer is an optional capability: an Engine serves files from its own
// request and writer, so conditional requests, ranges and HEAD keep their native
// semantics. The Engine stays responsible for marking the reply committed.
type FileServer interface {
	ServeFile(c *Context, name string) error
}

// File serves name with conditional and range support. The serving Engine must
// implement FileServer; engines that cannot serve files report ErrNotSupported.
func (c *Context) File(name string) error {
	if c.Committed() {
		return ErrResponseCommitted
	}

	server, ok := c.Response.writer.(FileServer)
	if !ok {
		return unsupported("file serving")
	}

	if c.Response.pending.disposition != "" {
		c.Response.publish("Content-Disposition", c.Response.pending.disposition)
	}

	return server.ServeFile(c, name)
}
