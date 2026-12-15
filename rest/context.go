package rest

import "io/fs"

// Context belongs to one request. It embeds the Response so reply methods are
// reached directly (c.JSON, c.Header, c.Status), and carries the Request plus the
// values available to handlers. Do not copy a Context or retain it after the
// handler returns.
type Context struct {
	Response
	Req Request

	deps  *deps
	route string
}

// Route returns the pattern that matched the request, such as "/users/{id}", or an
// empty string when no pattern matched. It is the template, not the request path.
func (c *Context) Route() string {
	return c.route
}

// Files returns the filesystem backing File and Download, or nil when the OS path
// is used. Engine capabilities that produce file replies read it here.
func (c *Context) Files() fs.FS {
	return c.deps.files
}

// Business returns the application-owned value stored with Mux.SetBusiness, or
// nil when the application supplied none. The framework never interprets it;
// typed accessors belong to the application layer.
func (c *Context) Business() any {
	return c.deps.business
}
