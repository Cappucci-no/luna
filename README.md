# Luna

A small Go web toolkit built on `net/http`: composable routing, request binding, and a deliberately asymmetric request/response API.

Requires Go 1.27 or newer. The HTTP layer uses the standard library.

## Request and response

A handler reads the request through `c.Req` and builds the reply directly on `c`. The response object is private: there is no `c.Resp`, and the same names can mean "read" on the request and "write" on the response without aliases.

```go
func Store(c *rest.Context) error {
	input, err := c.Req.Bind[CreateUser]()
	if err != nil {
		return err
	}
	user, err := service.Create(c.Req.Context(), input)
	if err != nil {
		return err
	}
	return c.Status(http.StatusCreated).JSON(user)
}
```

Request accessors:

```go
c.Route() // pattern that matched, such as "/users/{id}"; empty when none did
c.Req.Context()
c.Req.Method()
c.Req.Path()
c.Req.Host()
c.Req.Scheme()
c.Req.ClientIP()
c.Req.Param("id")
c.Req.Query("page")
c.Req.QueryValues()
c.Req.Header("Accept")
c.Req.HeaderValues("Accept")
c.Req.Cookie("token")
c.Req.Body()
c.Req.SetContext(ctx) // replaces the request's context; nil panics, as in net/http
c.Req.FormValue("name")
c.Req.FormFile("upload")
c.Req.Bind[CreateUser]()
c.Req.Validate[CreateUser]()
```

`Request` is a view over the `*http.Request`: it exposes the values a handler needs
(`Method`, `Path`, `Param`, `Host`, `RawQuery`, `Scheme`, `RemoteAddr`, `Header`,
`Body`, `Context`) and keeps the raw request for standard-library interoperability.
`Param` reads `PathValue`, so captured values keep `http.ServeMux` semantics. `Body()`
returns an `io.Reader`; when `Config.Limits.Body` is positive the request sits behind
`http.MaxBytesReader`, reads past the limit fail, and binding maps that failure to 413.

Response builders. Property methods return `*rest.Response` (reached through the embedded response) so they chain before a content method; content methods return `error` so a handler can `return` the result:

```go
c.Status(code) *rest.Response
c.Header(name, value) *rest.Response
c.Cookie(cookie) *rest.Response

c.JSON(v) error
c.XML(v) error
c.Text(s) error
c.HTML(s) error
c.Blob(data, contentType) error
c.Render(name, data) error
c.NoContent() error
c.Redirect(location) error
c.Stream(reader, contentType) error
c.StreamFunc(func(*rest.Response) error) error
c.Flush() error
c.File(name) error
c.Download(name, filename) error
```

Standard-library handlers adapt through `rest.WrapHandler(http.Handler)` or `rest.WrapHandlerFunc(http.HandlerFunc)`; `Router.Handle` and `Router.HandleFunc` register them directly. They receive `Response.HTTPWriter()`, the same writer the phase machine owns, so a wrapped handler and the framework never write through two different status records. `StreamFunc` receives the `Response` itself and writes through it; `Flush` writes any pending reply and then flushes through `http.NewResponseController`.

```go
return c.Status(201).
	Header("X-Version", "1").
	Cookie(&http.Cookie{Name: "created", Value: "1"}).
	JSON(user)
```

Property methods set the pending response. Content methods declare a complete reply (default status, media metadata, body or deferred producer) and replace the previous declaration while keeping an explicit status set with `Status`, so `c.Status(201).JSON(v)` yields a 201 JSON reply. Replacing a declaration clears representation metadata from the old reply (`Content-Type`, `Content-Length`, `Location`, validators and related entity headers); ordinary explicit headers and cookies survive. An explicit header set after the replacement wins over the declaration's framework default.

`c.Header` and `c.Cookie` set explicit fields that survive into the final reply, including an error reply, so middleware can add them even after `next` returns. Framework-generated fields (`Content-Type`, `Location`, `Content-Disposition`) belong to the current declaration and are replaced along with it.

Declared output is written after the handler and error handling complete; each matched request goes through the handler, error handling, `OnResponse` finalizers, and the final write. `JSON` and `XML` encode at declaration time, so an encoding failure becomes a clean error reply. `Render` and `StreamFunc` run when the reply is written, except for `HEAD` and statuses that forbid a body. `204`, `205`, and `304` suppress the body and skip JSON/XML encoding. Register `c.OnResponse(func(*rest.Response))` to observe the final status or add a header right before commit.

## Errors

```go
type Handler func(c *rest.Context) error
type Middleware func(c *rest.Context, next rest.Handler) error
type ErrorHandler func(c *rest.Context, err error) error
```

Handlers return domain or application errors without choosing an HTTP status. The application maps those errors where it assembles the application:

```go
app := luna.New(luna.Options{
	Errors: func(e *rest.Errors) {
		e.Map(user.ErrNotFound, http.StatusNotFound)
		e.Map(user.ErrDuplicate, http.StatusConflict)
	},
})
```

`Map` matches with `errors.Is`, so a wrapped domain error matches its sentinel. It renders the status's standard message as JSON:

```json
{"message":"Not Found"}
```

The message comes from `http.StatusText`, never from `err.Error()`, so persistence
details and other internal causes stay out of the client reply. `Map` accepts
standard 4xx and 5xx statuses; a nil target or any other status panics while the
application is built. `rest.Options.Errors` is the same hook when using the Mux
directly.

Register rules in priority order: the first match handles the error. When the
default status and message are not enough, `Render` supplies the whole reply and
still follows the `ErrorHandler` contract. For example, the duplicate-user error
above can carry a stable code instead of using `Map`:

```go
e.Render(user.ErrDuplicate, func(c *rest.Context, err error) error {
	return c.Status(http.StatusConflict).JSON(map[string]string{
		"message": "user already exists",
		"code":    "user_duplicate",
	})
})
```

Mappings are copied into the Mux at construction. An unmatched error goes to the
handler installed with `Default`, or to `DefaultErrorHandler` when none is set:

```go
luna.New(luna.Options{
	Errors: func(e *rest.Errors) {
		e.Map(user.ErrNotFound, http.StatusNotFound)
		e.Default(func(c *rest.Context, err error) error {
			slog.ErrorContext(c.Req.Context(), "unhandled", "error", err)

			return rest.DefaultErrorHandler(c, err)
		})
	},
})
```

`DefaultErrorHandler` renders `validation.Errors` as a 422 with field messages,
recognises framework HTTP errors (bad request, not found, method not allowed,
unsupported media type, timeout, too large), and turns every other error,
including an unmapped application error that implements `StatusCode`, into:

```json
{"message":"Internal Server Error"}
```

An `ErrorHandler` returns `error`. Returning nil accepts the reply it declared,
and the Mux commits that reply after the handler returns. Returning an error,
panicking, or returning nil without declaring a reply makes the error handler
itself fail. While the reply is uncommitted, the Mux discards it and writes a
fixed `500` with `{"message":"Internal Server Error"}` through the framework
path, bypassing custom renderers and `OnResponse` callbacks. The original error
and the handler failure are both recorded, and the custom error handler is not
invoked again. If the error handler already committed its reply when it fails,
the Mux logs both errors and aborts the connection through
`http.ErrAbortHandler`, so a second status cannot be sent.

`DefaultErrorHandler` follows the same signature and returns the reply write
error, or `ErrResponseCommitted` when the response is already committed.
`Map`, `Render` and `Default` are the whole configuration surface: rules match in
registration order, `Default` handles what no rule matches, and the fixed `500`
above is the only path the framework keeps for itself, so a failing error handler
can never recurse. Everything is configured before serving; the Mux copies the
registration when it is built. Handler, middleware, response-write and
error-handler panics are recovered and logged with the panic value and stack. `http.ErrAbortHandler` is forwarded to the
server. A business error after a response is committed is logged without
replacing the reply; a panic or write failure after commitment aborts the
connection so a partial reply cannot continue.

## Routing

```go
app := luna.New() // embeds *rest.Mux

app.Prefix("/api").Middleware(auth).Group(func(api *rest.Router) {
	api.Get("/users/{id}", showUser)
	api.Post("/users", storeUser)
})
```

Patterns follow `http.ServeMux`: `/{$}` matches only the root, `/docs/` matches a subtree, `{id}` matches one segment, `{path...}` captures the remainder, and GET also matches HEAD.

- `Options.Middleware` applies to every matched route; the `http.ServeMux` replies for unmatched paths and wrong methods never enter the pipeline and do not run middleware.
- `Router.Middleware` returns an independent scope; only routes registered through it receive those middleware. Discarding the return value registers nothing.
- `Options.Routes` registers a module's routes while the `App` is built, so a `func(*rest.Router)` composes from `luna.New` without a second wiring step.

```go
app := luna.New(luna.Options{Routes: func(r *rest.Router) {
	r.Prefix("/api/v1").Group(api.Register)
}})

app.Get("/users", func(c *rest.Context) error { return c.JSON(listUsers(c)) })

if err := app.Run(); err != nil {
	return err
}
```
- `Route.Middleware` adds middleware to a single route.
- Derived scopes share the route table and keep their own `Prefix`, `Host`, and `Name` attributes.
- Register routes before the first request; the first request mounts the route table on the internal `http.ServeMux`, and registering afterwards panics.

`Router` also provides `Handle`/`HandleFunc` for standard `http.Handler` values.

## Binding

Binding splits into a generic API that returns the value and an `Into` API that
targets an existing object. Go has no method overloading, so the two cannot share
one name; this mirrors the `Bind`/`BindInto` split.

```go
// Primary: decode into a fresh value of T.
input, err := c.Req.Bind[CreateUser]()
```

```go
// Base: bind into an existing object. This is the only way to prefill defaults,
// reuse a stored value, or bind one value from several sources.
var input CreateUser
input.Status = "active"
if err := c.Req.BindQueryInto(&input); err != nil {
	return err
}
```

`Bind`/`BindInto` dispatch on `Content-Type` and never merge query or path values.
JSON and XML bodies, including structured-syntax types ending in `+json` or `+xml`,
use the matching decoder.
Each source also has a pair: `BindJSON[T]()`/`BindJSONInto(&v)`,
`BindXML`, `BindForm`, `BindQuery`, `BindPath`, `BindHeader`, `BindCookie`.
`BindForm`/`BindFormInto` (and `FormValue`/`FormFile`) accept only
`application/x-www-form-urlencoded` and `multipart/form-data`; any other Content-Type
reports 415 instead of silently binding nothing.

The generic method returns the zero value of `T` together with a non-nil error, so
check `err` before using the value. The `Into` methods bind in place: when an error
occurs partway through, fields already visited may hold new values, so discard or
repair the target before using it. Both forms share one binder. Text binding takes a
struct with explicit source tags and supports strings, bools, integers, floats,
pointers, slices, and `encoding.TextUnmarshaler`. Missing fields keep their value.
A `Request` belongs to one handler goroutine; its lazy query and form parsing is
not safe for concurrent use.

`Limits.Body` is applied once with `http.MaxBytesReader` at the request boundary, so
JSON, XML, form, and multipart parsing all read through the same bounded body.
Multipart buffering is `Config.MultipartMemory`, and every parsed temporary file is
removed when the request finishes, including after a panic.
`Upload.ContentType` and `Upload.Extension` inspect at most the first 512 bytes; a
shorter file is still detected normally, while an empty or unreadable file reports
`application/octet-stream` and falls back to the filename extension.

Framework mapping: malformed input is 400, oversized bodies 413, read timeouts 408, and an unsupported `Content-Type` 415. Unsupported binding targets are programming errors and surface as 500.

Generic methods are a Go 1.27 feature; `go.mod` requires `go 1.27`.

## Validation

Validation rules live in the standalone `validation` package and attach to a struct
through its `Rules` method. On `Request`, binding and validation come in the same
generic/Into pair as binding:

```go
input, err := c.Req.Validate[StoreUser]() // bind a fresh value, then validate
```

```go
var input StoreUser
err := c.Req.ValidateInto(&input) // bind an existing value, then validate
```

`Validate[T]()` and `ValidateInto` reuse `Bind[T]()`/`BindInto` and then run the
`validation` package; the generic form returns the zero value of T alongside an error.
A validation failure returns `validation.Errors`, rendered as 422 by the default error
handler. `Bind[T]()`/`BindInto` remain available when validation is not wanted.

## Configuration

```go
app := luna.New(luna.Options{
	Configure: func(c *luna.Config) {
		c.App.Name = "orders"
		c.App.Env = "production"
		c.Server.Host = "127.0.0.1"
		c.Server.Port = 9090
		c.Server.MaxConnections = 4096
		c.Server.MaxFileUploads = 10
		c.Server.MaxInputVars = 500
		c.Server.BodyTimeout = 30 * time.Second
		c.Log.Format = "json"
		c.Log.Access.Enabled = true
	},
	Renderer: renderer,
})
```

```go
type Config struct {
	App    AppConfig
	Server ServerConfig
	Log    LogConfig
}

type ServerConfig struct {
	Host            string
	Port            int
	ShutdownTimeout time.Duration
	MaxConnections  int
	MaxFileUploads  int
	MaxInputVars    int
	BodyTimeout     time.Duration
}
```

`Configure` receives `DefaultConfig()`. `App` is application metadata modules read through `App.Config()`; the framework attaches `Name` and `Env` to every log line and otherwise leaves the value to the application. `Server` states the facts only the transport can know — the socket, the connection cap, the request size and form limits — and `luna` derives the REST request policy from it once, at construction, so a limit is stated in one place and a mutation after `New` cannot reach the running app.

Per-request policy is `rest.Config`: plain values, no functions and no runtime
dependencies, so a caller can derive, compare, or serialize it. A standalone core
configures it directly:

```go
type Config struct {
	Timeout                   time.Duration
	BodyTimeout               time.Duration
	Limits                    Limits
	MultipartMemory           int64
	DisallowUnknownJSONFields bool
	AccessLog                 AccessLog
}

type Limits struct {
	Body    int64
	Uploads int64
	Fields  int
	Files   int
}
```

Every timeout and limit is disabled by zero, and `rest.NoLimit` states that intent. `Timeout` bounds one handler's execution, `BodyTimeout` bounds reading the body, `Limits.Body` caps the whole body through `http.MaxBytesReader`, `Uploads` caps the summed size of multipart file parts, and `Fields` and `Files` cap the form shape; exceeding any of them answers 413. `MultipartMemory` is the in-memory threshold for multipart parts.

A route overrides what it names while registration is still open:

```go
r.Post("/uploads", handler).Limits(rest.Limits{Uploads: 512 << 20, Files: 5})
r.Get("/events", stream).Timeout(0) // no deadline: the reply streams
```

Fields left at zero keep the configured limit. `Route.Timeout(0)` disables the deadline for that route only, which a streaming reply needs; a handler must still return once its context is done, because Go cannot interrupt one that ignores it. An expired deadline answers 503.

A handler deadline is opt-in because it is not free: `context.WithTimeout` costs
about 160 ns and four allocations per request, whether or not the handler runs
long. `Timeout` therefore defaults to zero, and the transport's `ReadTimeout` and
`WriteTimeout` bound a slow connection without a per-request cost. `BodyTimeout`
defaults to 60 s and is armed only when the handler first reads the body, so a
request that carries none pays nothing.

Runtime dependencies are flat fields of `luna.Options` and of the `rest.Options` a standalone core builds: `IPResolver` maps a remote address to a client address, `Files` selects the `fs.FS` used by `File`/`Download` (otherwise the OS path is used), and `Renderer` is required before `Render`.  REST carries no logger; see Logging.

## Logging

```go
app := luna.New(luna.Options{
	Configure: func(c *luna.Config) {
		c.Log.Level = slog.LevelDebug
		c.Log.Format = "json"
	},
})
```

```go
type LogConfig struct {
	Level  slog.Level
	Format string // "text" (zero value), "json", or "pretty"
	Access rest.AccessLog
}
```

| Format | Output | Use |
| --- | --- | --- |
| `text` | `level=INFO msg="…" key=value` | files and general environments, the zero value |
| `json` | one JSON object per line | production, log pipelines, OpenTelemetry collectors |
| `pretty` | aligned, colourised rows | a terminal during development |

`pretty` renders one row per record for a person, aligned in columns and coloured only when the destination is a terminal and `NO_COLOR` is unset — no colour when the output is redirected to a file or a pipe:

```
17:10:01.000 INFO  GET    /health         200  128µs
17:10:01.002 WARN  GET    /users/42       404   92µs route=/users/{id} request_id=01JH8K3X7M
17:10:01.010 ERROR POST   /orders         500   1.42s request_id=01JH8K3X7M
17:10:01.011 INFO  services: started addr=:8080
```

A record that carries a request's `method`, `path` and `status` renders as an access row: method, path, status and duration in columns, no message, because the request is the subject. Every other record renders its message followed by its attributes, and the path column widens as an application serves longer paths.

`pretty` changes how a value is presented, never the value. A request id keeps its full length on every row, and a string that would be ambiguous to read — one containing a space, a quote or an `=` — is quoted:

```
17:10:01.010 ERROR request failed error="dial tcp: connection refused" request_id=01JH8K3X7M9Q
```

A value that spans lines, such as a panic stack, opens a block of its own: the key ends with a colon and the lines follow, indented under the message column and prefixed with a bar, so they read as one record rather than as loose text:

```
17:10:01.010 ERROR handler panic method=GET path=/orders error="unexpected nil pointer" request_id=01JH8K3X7M9Q stack:
                   │ goroutine 38 [running]:
                   │ runtime/debug.Stack()
                   │ 	/runtime/debug/stack.go:26
```

A recovered panic is logged once with its cause and stack; the reply path does not record the same panic again. An ordinary error that becomes a 5xx reply is logged once as `request failed` after the error handler resolves the status. When the `ErrorHandler` itself fails, an `error handler failed` record carries both the original `error` and `handler_error`; a panic inside it is also recorded with its stack. A failed fallback write is recorded before the connection aborts, and the access row still reports the status the client received.

Logging belongs to the application, not to the HTTP layer. Luna writes through the standard library's `log/slog`, so a handler logs with `slog.InfoContext(c.Req.Context(), ...)` and no module carries its own logger: REST error and panic reports, the application services graph and any future database, cache or queue package all share the process logger.

`luna.Options.Logger` overrides `Config.Log` outright when supplied; the two never both apply. `Run` installs the resulting logger as `slog.Default`, `New` and `Serve` leave the process logger untouched, and `rest.New` never changes it either. An application embedded through `Serve` therefore keeps its host's logging, while `luna.Runtime.Logger` still returns the application logger for code that runs outside a request.

`Run` also logs its own failures — a failed listen or an abnormal server exit — at error level before returning the error, so the application only has to choose an exit code. Note that `slog.SetDefault` routes the standard library `log` package through the same handler at info level, so `log.Fatal` would report a startup failure as an info record; use `slog.Error` or the returned error instead.

### Access log

The framework records each completed request itself, because only the REST core knows the status a request actually sent — including a status an `ErrorHandler` produced — and it also runs while a request aborts:

```go
Configure: func(c *luna.Config) {
	c.Log.Access.Enabled = true
	c.Log.Access.SkipPaths = []string{"/health"}
},
```

```go
type AccessLog struct {
	Enabled   bool
	SkipPaths []string
}
```

The record is written once the reply is final, at `INFO` below 400, `WARN` for a 4xx and `ERROR` for a 5xx. It carries `method`, `path`, `status` and `duration_ms`, plus `route` when the matched pattern differs from the path, `size` when a body was sent, and every attribute the request context carries through `log.With` — so a request id added by middleware appears without the framework knowing that middleware. A request aborted before it declared a status is recorded as 500.

Requests that `http.ServeMux` answers before reaching a route — unmatched paths, wrong methods, redirects — never enter the pipeline and are not recorded; register a route for them when they must appear.

### Request context

`log` attaches key-value pairs to a request's context, and the logger's handler is wrapped so every record written with that context carries them — including the records REST writes when a handler fails or a panic is recovered:

```go
func Tenant(c *rest.Context, next rest.Handler) error {
	tenant, _, _ := strings.Cut(c.Req.Host(), ".")
	c.Req.SetContext(log.With(c.Req.Context(), "tenant", tenant))

	return next(c)
}
```

`SetContext` replaces the request with a shallow copy that carries the derived context, so one value is the request's context everywhere: `c.Req.Context()`, the framework's own records, and a handler registered with `WrapHandler`.

```go
ctx := log.With(ctx, "tenant", "acme", slog.Int("plan", 2)) // replaces the same keys in place
slog.InfoContext(ctx, "Order placed.", "order", 42)         // tenant=acme plan=2 order=42
log.Handler(inner)                                          // wraps once; an already wrapped handler is returned as is
log.Without(ctx, "plan")                                    // drops one key
log.Value(ctx, "tenant")                                    // slog.Value, ok
log.Attrs(ctx)                                              // copy, in first-added order
```

Context attributes always land at the top level of the record, so `slog.WithGroup("billing")` nests only the attributes of that call. Values that must travel with the context but never reach log output use `log.WithHidden(ctx, "impersonator", id)` and read back with `log.Hidden[int64](ctx, "impersonator")`; a value of another type converts through JSON, so an `int` stored by one layer reads as the `int64` another layer asks for.

`luna.Options.Logger` overrides `Config.Log` outright when supplied; the two never both apply, and its handler is wrapped the same way so context attributes work either way.

## Application services

```go
// services.New builds the application's own graph once, at startup.
func New(runtime luna.Runtime) (*Services, error) {
	graph, err := build(runtime.Config())
	if err != nil {
		return nil, err
	}
	runtime.OnShutdown(func(context.Context) error { return graph.Close() })

	return graph, nil
}

// From hands a handler its dependencies with one type assertion.
func From(c *rest.Context) *Services {
	graph, ok := luna.ServicesOf[*Services](c)
	if !ok {
		panic("services are not configured")
	}

	return graph
}

app := luna.New(luna.Options{Services: luna.BuildServices(services.New)})
app.Get("/users/{id}", func(c *rest.Context) error {
	return c.JSON(services.From(c).Users.Find(c.Req.Param("id")))
})
```

`Options.Services` builds an application value on the first `Run` or `Serve` and publishes it to every request through `Context.Business`, wrapped by the typed `ServicesOf`. Nothing is stored in a package variable and nothing is rebuilt per request: a handler pays one type assertion and, when the application does not use services, nothing at all.

`luna.Runtime` is what a constructor may use while the graph is being built: `Logger` (the application logger), `Config` (the resolved `luna.Config`) and `OnShutdown`. Hooks run once, after the server stops and in reverse registration order, so a service that depends on another is torn down first; `Shutdown` passes its context, and `Close` supplies a fresh one bounded by `Config.ShutdownTimeout`. A failing hook never hides the others, and every failure is joined into the shutdown result.

A build failure is permanent: `Run` and `Serve` return it instead of serving a half-configured application. Keep the framework's serializable settings in `rest.Config` and the application's own configuration inside its services value; the two layers stay separate.

## Server lifecycle

```go
app := luna.New(luna.Options{
	Configure: func(c *luna.Config) { c.Server.Port = 9090 },
})
app.Get("/health", health)
return app.Run()
```

`luna.Run(options...)` is shorthand for `New(options...).Run()`, so a `main` only builds options. Both accept zero or one `Options`; a second is a programming error and panics, because configuration callbacks are never merged.

| Entry point | Lifetime |
| --- | --- |
| `luna.Main(options...)` | runs and exits the process, logs the failure; the name carries the ownership |
| `luna.Run(options...) error` | runs until SIGINT/SIGTERM and returns the error |
| `New(options...).Run() error` | same, on an `App` that is already built |
| `New(options...).RunContext(ctx) error` | runs until `ctx` is cancelled, for a host that owns signals or deadlines |
| `New(options...).Serve(ctx, listener) error` | serves an existing listener and drains on cancellation |

`Run` listens on `Config.Server` (`Host` and `Port` joined for `net.Listen`), caps concurrently served connections at `MaxConnections`, and handles SIGINT/SIGTERM. `Shutdown(ctx)` performs one shared graceful drain; `Close` stops immediately by closing the server's listeners and connections without waiting for active handlers. Construction performs no I/O. A library never calls `os.Exit`, so `Run` returns its error and `Main` — the function that says it exits — is the only thing that terminates the process.

## Performance

The numbers below come from the harness kept under `.tmp/bench2` (not shipped): a
fresh server process per cell, `GOMAXPROCS=4`, loopback HTTP/1.1 keep-alive,
400 ms warm-up, 1.5 s measured, five rounds, medians reported, every response
validated. 225 cells, 30.9 M requests, 0 errors. Treat them as ratios within one
run — the same configuration moved ±20% between runs on a loaded machine — not as
absolute capacity.

Median requests per second. `Luna` is a full `luna.New(...).Run()` and `REST core` a
standalone `rest.New()` on `http.Server`, both serving the same three routes as the
baselines with the shipped defaults (no handler deadline, access log off):

| scenario | concurrency | net/http ServeMux | REST core | Luna | Fiber v3 | Gin |
|---|---|---|---|---|---|---|
| static text | 1 | 38 186 | 37 735 | 38 665 | 45 701 | 37 802 |
| static text | 32 | 120 165 | 119 068 | 119 779 | 119 493 | 119 053 |
| static text | 128 | 116 696 | 117 760 | 117 346 | 117 371 | 117 347 |
| path param | 1 | 38 059 | 37 837 | 38 662 | 45 089 | 38 203 |
| path param | 32 | 120 717 | 119 275 | 120 233 | 120 151 | 119 805 |
| path param | 128 | 117 882 | 117 687 | 117 773 | 117 566 | 117 693 |
| JSON reply | 1 | 38 053 | 36 800 | 37 463 | 43 499 | 36 905 |
| JSON reply | 32 | 118 976 | 119 343 | 118 487 | 117 407 | 118 809 |
| JSON reply | 128 | 117 178 | 117 005 | 116 955 | 118 530 | 117 066 |

Reading: over a real loopback HTTP cycle Luna sits within ±2% of a bare `ServeMux`
and of Gin at every concurrency — the framework's own per-request cost is a small
fraction of one request's syscalls. Fiber, which speaks HTTP directly through
fasthttp, is 14–18% faster at concurrency 1 and loses that advantage once the
connection path saturates. Concurrency 128 cells converge on ~117 k for every
implementation because the load generator on the same ten-core box becomes the
limit, so those cells only show that nothing collapses under saturation.

Per request the difference is visible, measured with `go test -bench` on one static
text reply over `httptest`:

| configuration | ns/op | allocations |
|---|---|---|
| bare `http.ServeMux` handler | 74 | 1 (48 B) |
| REST core, shipped defaults | 162 | 1 (52 B) |
| REST core, `BodyTimeout` armed, body never read | 167 | 1 (52 B) |
| REST core, `Timeout: 30s` | 361 | 6 (648 B) |
| REST core, access log on | 1 196 | 2 (370 B) |

The framework's own cost is therefore about 88 ns beyond `ServeMux`, with one
allocation: route match, the pooled `rest.Context`, header writing and the reply
phase machine. Two settings add a fixed per-request price — a handler deadline
(~200 ns, five allocations) and the access log (~1 µs, the record's encoding and
write) — so both are off unless asked for.

## Transport

One transport ships: `net/http`, and the REST core is built directly on it. The core
module has no `require` and no `replace`, and the repository is a single module:

```sh
go.mod     luna, log, rest, validation
go.work    local workspace over the single module
```

```
rest ──▶ net/http            (zero third-party dependencies)
  │
  └────▶ log (stdlib only)
```

`Mux` implements `http.Handler`. The first request mounts every registered route on an
internal `http.ServeMux` and turns each `rest.Pattern` into its pattern string, so
routing, method selection, trailing-slash redirects, and `{name}` / `{name...}` path
values keep the standard library's semantics instead of a parallel implementation.
`Request` is a view over `*http.Request` and `Response` a phase machine over
`http.ResponseWriter`, so no adapter layer sits between the core and the transport.

```sh
go test ./...                 # everything, from the root
go build ./examples/hello
```

Release check: close the workspace and prove the module stands alone.

```sh
GOWORK=off go list -m all     # only github.com/Cappucci-no/luna
GOWORK=off go test ./...
```

`examples/hello` runs the whole application.

A library host that owns its own server can use the core alone:

```go
mux := rest.New()
mux.Get("/health", health)

return http.ListenAndServe(":8080", mux)
```

`rest.New` accepts zero or one `Options`; a second is a programming error and panics.
`Mux.SetPrepare(func() error)` installs a startup hook that runs once, before the first
request routes; `luna` uses it to build the business container, so a host that serves
the Mux directly performs the same startup as one that calls `Run`.
`Options.Routes` registers the module's routes while the Mux is built, the same field
`luna.Options` passes through, so a `func(*rest.Router)` composes in both cases.

## Transport capabilities

Everything beyond reading a request and writing a response is a standard-library call
on the same `*http.Request` / `http.ResponseWriter` pair rather than an optional
capability:

| Behaviour          | Implementation                                                        |
| ------------------ | --------------------------------------------------------------------- |
| files and ranges   | `http.ServeFile` / `http.ServeFileFS` over `Response.HTTPWriter()`     |
| standard handlers  | `http.Handler` run on the same writer, then the phase machine commits  |
| flushing           | `http.NewResponseController(writer).Flush()`                           |
| body limit         | `http.MaxBytesReader`, once, at the request boundary                   |
| form parsing       | `ParseForm` / `ParseMultipartForm(Config.MultipartMemory)`, then `Limits` |
| routing            | `http.ServeMux` patterns                                               |

Native handlers and file serving receive `Response.HTTPWriter()`, a constrained
`http.ResponseWriter` that shares the pending header map and routes status, body, and
flush operations through `Response`. The standard library therefore owns the protocol
details — ranges, conditional requests, HEAD handling — while `Response` keeps
ownership of the phase, status, and size that the access log reports.

## Check

```sh
go test -race ./...
go vet ./...
```
