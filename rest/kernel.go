package rest

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"sync"
)

// Kernel runs middleware, dispatches requests, and commits responses.
// Complete route registration before serving.
type Kernel struct {
	Router
	once sync.Once

	config       Config
	handler      Handler
	errorHandler ErrorHandler
	renderer     Renderer
	ipResolver   IPResolver
	files        fs.FS
	logger       *slog.Logger
}

var _ http.Handler = (*Kernel)(nil)

// contexts recycles Context values between requests.
var contexts = sync.Pool{New: func() any { return new(Context) }}

// New accepts zero or one Options value.
func New(options ...Options) *Kernel {
	var opts Options
	if len(options) != 0 {
		opts = options[0]
	}

	cfg := DefaultConfig()
	if opts.Configure != nil {
		opts.Configure(&cfg)
	}

	if opts.Engine == nil {
		opts.Engine = http.NewServeMux()
	}

	k := &Kernel{
		Router:     Router{table: &table{engine: opts.Engine}},
		config:     cfg,
		renderer:   opts.Renderer,
		ipResolver: opts.IPResolver,
		files:      opts.Files,
		logger:     opts.Logger,
	}
	if k.logger == nil {
		k.logger = slog.Default()
	}

	k.SetErrorHandler(opts.ErrorHandler)

	var chain Chain
	if opts.Middleware != nil {
		opts.Middleware(&chain)
	}

	k.handler = Handler(k.dispatch).Through(chain...)

	return k
}

// SetErrorHandler replaces error handling. Nil restores the default.
func (k *Kernel) SetErrorHandler(handler ErrorHandler) {
	if handler == nil {
		handler = DefaultErrorHandler
	}

	k.errorHandler = handler
}

// ServeHTTP implements http.Handler.
func (k *Kernel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	k.once.Do(k.compileRoutes)

	c := contexts.Get().(*Context)
	c.Req = Request{Request: r, kernel: k}
	c.Response.writer.raw = w
	defer c.release()

	if limit := k.config.MaxBodyBytes; limit > 0 && r.Body != http.NoBody {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}

	k.serve(c)
}

// serve runs the four request stages: execute, handle error, finalize, commit.
func (k *Kernel) serve(c *Context) {
	if err := k.execute(c); err != nil {
		k.handleError(c, err)
	}

	c.Response.finalize()

	// A committed reply (streaming, hijack, partial write) cannot be rewritten;
	// committing again would fail and abort. Leave it as sent.
	if c.Committed() {
		return
	}

	writeErr := k.commit(c)
	if writeErr == nil {
		return
	}

	// Report the failure to the error handler. It logs and does not rewrite an
	// already committed reply; a clean one is replaced with an error reply.
	k.handleError(c, writeErr)

	if !c.Committed() {
		if err := c.Response.write(c); err != nil {
			logError(c, "failed to write error response", err)
			panic(http.ErrAbortHandler)
		}
	}
}

// commit writes the reply, converting a producer panic into an error so the
// caller can render it before the connection commits.
func (k *Kernel) commit(c *Context) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			cause := panicCause(recovered)
			if cause == http.ErrAbortHandler {
				panic(cause)
			}

			err = panicError(cause)
		}
	}()

	return c.Response.write(c)
}

// execute runs the middleware chain, keeping the handler error for the next
// stage. A recovered panic becomes an internal server error unless it is
// http.ErrAbortHandler, which is re-panicked so net/http aborts the connection.
func (k *Kernel) execute(c *Context) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			cause := panicCause(recovered)
			if cause == http.ErrAbortHandler {
				panic(cause)
			}

			err = panicError(cause)
		}
	}()

	return k.handler(c)
}

// handleError renders err into the reply after a stage fails. The whole reply
// declaration is replaced; explicit headers and finalizers are kept. The error
// handler decides whether a committed reply can still be written.
func (k *Kernel) handleError(c *Context, err error) {
	c.Response.reset()
	k.errorHandler(c, err)

	// An error handler that writes nothing must not fall through to net/http's
	// implicit 200. Commit a bare 500 so a failure never looks like a success to
	// the client.
	if !c.Response.declared() {
		c.Status(http.StatusInternalServerError).NoContent()
	}
}

// panicCause converts a recovered value into an error.
func panicCause(recovered any) error {
	if cause, ok := recovered.(error); ok {
		return cause
	}

	return fmt.Errorf("%v", recovered)
}

// panicError wraps a recovered panic cause as an internal server error.
func panicError(cause error) error {
	return &httpError{code: http.StatusInternalServerError, cause: fmt.Errorf("rest: handler panic: %w", cause)}
}

// compileRoutes folds each route's middleware into its handler on first request.
func (k *Kernel) compileRoutes() {
	for _, route := range k.table.routes {
		route.handler = route.handler.Through(route.chain...)
		route.chain = nil
	}
}

// dispatch matches the request through the engine and runs the selected handler.
func (k *Kernel) dispatch(c *Context) error {
	k.table.engine.ServeHTTP((*engineWriter)(c), c.Req.Request)

	m := &c.match
	if m.handler != nil {
		return m.handler(c)
	}

	switch m.code {
	case http.StatusMethodNotAllowed:
		c.Header("Allow", m.header.Get("Allow"))

		return errMethodNotAllowed
	case http.StatusNotFound:
		return errNotFound
	default:
		// Redirects and other engine replies stay on match and are sent by write
		// once the middleware returns, unless a caller declares a reply.
		return nil
	}
}

// release clears the Context and returns it to the pool.
func (c *Context) release() {
	if form := c.Req.MultipartForm; form != nil {
		_ = form.RemoveAll()
	}

	// Reuse small redirect bodies without pinning large engine replies.
	buf := c.match.body
	*c = Context{}
	if cap(buf) <= 4<<10 {
		c.match.body = buf[:0]
	}

	contexts.Put(c)
}

// match holds the selected handler or the engine's own response until middleware
// returns. Bodies for 404 and 405 are discarded.
type match struct {
	handler Handler
	header  http.Header
	code    int
	body    []byte
}

// engineWriter lets the engine write over the same Context without exposing
// http.ResponseWriter methods on Context. The header view is a lazy clone: it
// copies published headers only when the engine reads or writes them, so a
// matched route that never touches the engine header does no work.
type engineWriter Context

func (w *engineWriter) Header() http.Header {
	if w.match.header == nil {
		w.match.header = w.Response.writer.Header().Clone()
	}

	return w.match.header
}

func (w *engineWriter) WriteHeader(code int) {
	if w.match.code == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.match.code = code
	}
}

func (w *engineWriter) Write(data []byte) (int, error) {
	m := &w.match
	if m.code == 0 {
		m.code = http.StatusOK
	}

	if m.code != http.StatusNotFound && m.code != http.StatusMethodNotAllowed {
		m.body = append(m.body, data...)
	}

	return len(data), nil
}
