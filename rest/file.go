package rest

// FileServer is an optional capability: an Engine serves files through the core
// Response adapter, so conditional requests, ranges and HEAD keep their native
// semantics and commitment stays in Response.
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

	return server.ServeFile(c, name)
}
