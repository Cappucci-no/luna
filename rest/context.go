package rest

// Context belongs to one request. It embeds the Response so response fields and
// content methods are reached directly (c.JSON, c.Header, c.Status), and owns the
// request plus the request lifecycle. Do not copy a Context or retain it after
// the handler returns.
type Context struct {
	Response
	Req Request

	match match
}
