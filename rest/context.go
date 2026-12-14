package rest

import "io/fs"

// Context belongs to one request. It embeds the Response so reply methods are
// reached directly (c.JSON, c.Header, c.Status), and carries the Request plus the
// values available to handlers. Do not copy a Context or retain it after the
// handler returns.
type Context struct {
	Response
	Req Request

	services *Services
}

// Files returns the filesystem backing File and Download, or nil when the OS path
// is used. Engine capabilities that produce file replies read it here.
func (c *Context) Files() fs.FS {
	return c.services.files
}
