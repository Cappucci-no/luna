# Luna

A small Go web toolkit built on `net/http`: composable routing, request binding, and a deliberately asymmetric request/response API. Its core is split into a router that compiles declarations, a kernel that owns the HTTP lifecycle, and a `Context`/`Handler` API for application code.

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
(`Method`, `Path`, `Param`, `Host`, `Scheme`, `ClientIP`, `Query`, `Header`, `Cookie`,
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
application is built. `rest.Options.Errors` is the same hook when using the REST core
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

Mappings are copied into the kernel's error policy at startup. An unmatched error goes to the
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

Mappings are not a substitute for reporting. Error rendering and error reporting
are separate: `Errors.Handle` only chooses and writes the reply, while the kernel
reports failures at the boundary where they occur. Each distinct failure is
reported through `Errors.Report`, when set, and recorded in the kernel logger;
`Ignore` is evaluated independently for every error, including panics. Access
logging remains independent and still records every completed request.

- A normal handler or middleware error whose final response is a 5xx is logged as
  `request failed` and reported once. A mapped 4xx response is not reported as a
  server failure.
- If the error handler returns an error, panics, or returns nil without declaring
  a reply, both the original error and the error-handler failure are logged under
  `error handler failed` and passed to `Errors.Report`. Suppressing the original
  with `Ignore` does not suppress the error-handler failure.
- If writing the error reply fails, both the original error and the write failure
  are logged under `error response failed`. The write failure is reported at this
  boundary; the original error is reported there too unless it was already
  reported for an earlier 5xx decision. A panic in `Report` or `Ignore` is logged
  and never recursively reported.

```go
luna.New(luna.Options{
	Errors: func(e *rest.Errors) {
		e.Ignore = func(err error) bool { return errors.Is(err, context.Canceled) }
		e.Report = func(ctx context.Context, err error) {
			slog.ErrorContext(ctx, "application error", "error", err)
		}
	},
})
```

An `ErrorHandler` returns `error`. Returning nil accepts the reply it declared,
and the kernel commits that reply after the handler returns. Returning an error,
panicking, or returning nil without declaring a reply makes the error handler
itself fail. While the reply is uncommitted, the kernel discards it and writes a
fixed `500` with `{"message":"Internal Server Error"}` through the framework
path, bypassing custom renderers and `OnResponse` callbacks. The original error
and the handler failure are both recorded and both passed to `Errors.Report`, and
the custom error handler is not invoked again. If the error handler already
committed its reply when it fails, or if writing an uncommitted error reply fails,
the kernel records and reports the failure and aborts the connection through
`http.ErrAbortHandler`, so a second status cannot be sent. `Ignore` affects only
reporting: it never stops the fallback or abort path. If a fallback reply itself
fails to write, that write error is also logged and reported before aborting.

`DefaultErrorHandler` follows the same signature and returns the reply write
error, or `ErrResponseCommitted` when the response is already committed.
`Map`, `Render`, `Default`, `Ignore` and `Report` are the configuration surface:
rules match in registration order, `Default` handles what no rule matches, and
the fixed `500` above is the only path the framework keeps for itself, so a
failing error handler can never recurse. Everything is configured before serving;
the kernel receives its error policy at startup. Handler, middleware,
response-write and error-handler panics are recovered and logged with the panic
value and stack. Recovery is built into the kernel, so applications do not need
to register a recovery middleware. `http.ErrAbortHandler` is forwarded to the
server. A business error after a response is committed is logged without
replacing the reply and is still evaluated for `Errors.Report`; a panic or write
failure after commitment aborts the connection so a partial reply cannot continue.

## Routing

```go
app := luna.New() // embeds *rest.Router

app.Prefix("/api").Middleware(auth).Group(func(api *rest.Router) {
	api.Get("/users/{id}", showUser)
	api.Post("/users", storeUser)
})
```

Patterns follow `http.ServeMux`: `/{$}` matches only the root, `/docs/` matches a subtree, `{id}` matches one segment, `{path...}` captures the remainder, and GET also matches HEAD.

- Global middleware runs in the kernel before the dispatcher matches a route. It wraps matched handlers, 404s, 405s, and the standard library's trailing-slash redirects, and may end a request early. `c.Req.Param` is readable only after a route has matched.
- `Router.Middleware` returns an independent scope; only routes registered through it receive those middleware. Discarding the return value registers nothing.
- `Options.Routes` registers a module's routes while `New` is called; routes may also be added directly on `app` afterwards. The route table is compiled and frozen by startup, not by `New`.
- `Options.Middleware` is also where global middleware and trusted proxies are declared, using `luna.Middleware`.

```go
app := luna.New(luna.Options{
	Routes: func(r *rest.Router) {
		r.Prefix("/api/v1").Group(api.Register)
	},
	Middleware: func(m *luna.Middleware) {
		m.Global.Append(requestID)
		m.Proxies = []string{"127.0.0.1", "10.0.0.0/8"}
	},
})

app.Get("/users", func(c *rest.Context) error { return c.JSON(listUsers(c)) })

if err := app.Run(); err != nil {
	return err
}
```
- `Route.Middleware` adds middleware to a single route.
- Derived scopes share the route table and keep their own `Prefix`, `Host`, and `Name` attributes.
- `Run`, `Serve`, and the first direct `ServeHTTP` call compile the route table once. Registering a route afterwards panics. Invalid declarations, duplicate names, nil handlers, and invalid middleware are returned as startup errors instead of panicking in the request path when using `Run` or `Serve`.
- Route-level `Timeout` and `Limits` apply after `ServeMux` selects the route, so global middleware cannot make a route bypass those limits by reading the body before `next`. Global middleware that reads `Body` or `Form*` before calling `next` receives `ErrBodyNotReady`; route policy arms the body first.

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
		c.REST.Limits.Files = 10
		c.REST.Limits.Fields = 500
		c.REST.BodyTimeout = 30 * time.Second
		c.Log.Format = "json"
	},
	Views: renderer,
})
```

```go
type Config struct {
	App    AppConfig
	Server ServerConfig
	REST   rest.Config
	Log    LogConfig
}

type ServerConfig struct {
	Host            string
	Port            int
	ShutdownTimeout time.Duration
	MaxConnections  int
}
```

`New` starts with `DefaultConfig()` or a copy of the complete `Options.Config`,
then applies `Configure`. Server settings cover the listener, connection cap and
shutdown. Move the former `Server.MaxFileUploads`, `Server.MaxInputVars` and
`Server.BodyTimeout` settings to `REST.Limits.Files`, `REST.Limits.Fields` and
`REST.BodyTimeout` respectively. The application owns the resulting configuration.

Per-request policy is `rest.Config`: plain values, no functions and no runtime
dependencies, so a caller can derive, compare, or serialize it. A standalone core
configures it directly:

```go
type Config struct {
	Timeout                   time.Duration
	BodyTimeout               time.Duration
	RequestID                 bool
	AccessLog                 bool
	AccessLogLevel            slog.Level
	Limits                    Limits
	MultipartMemory           int64
	DisallowUnknownJSONFields bool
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

The handler timeout defaults to zero. The body read timeout defaults to 60 s
and starts on the first body read.

Runtime dependencies are declared where the application is assembled. `luna.Options` accepts `Views` for `Render`, `Files` for the filesystem used by `File`/`Download` (otherwise the OS path is used), `Logger` for application logging, and `Middleware` for both `Global` middleware and `Proxies`. Trusted proxies accept IP addresses, CIDR prefixes, and `"*"`; an untrusted `X-Forwarded-For` is ignored, while a trusted peer chain is walked from right to left. A malformed proxy entry is a startup error. The standalone `rest.Kernel` exposes the same resolved components as fields (`Views`, `Files`, `Proxies`, `Logger`, `Scope`), while `rest.New` accepts the corresponding options and derives a kernel for small services.

### Environment and presets

Use `github.com/Cappucci-no/luna/config` to read settings at startup.

```go
env := config.ReadEnv(config.Root())
cfg := luna.DefaultConfig()
cfg.Server.Port = env.Int("PORT", cfg.Server.Port)
cfg.REST.RequestID = env.Bool("REQUEST_ID", false)
if err := env.Err(); err != nil {
	return err
}

app := luna.New(luna.Options{Config: &cfg})
```

The Laravel Go-compatible settings moved to
`github.com/Cappucci-no/luna/config/preset`. Use `preset.FromEnv(env)` for
the component configuration and check `env.Err()` after reading all settings.
Context helpers now live at `preset.WithContext` and `preset.From`.
Applications choose which settings to pass to their services.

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
17:10:01.002 INFO  GET    /users/42       404   92µs route=/users/{id} request_id=01JH8K3X7M
17:10:01.010 INFO  POST   /orders         500   1.42s request_id=01JH8K3X7M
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

A recovered panic is logged once with its cause and stack; the reply path does not record the same panic again. An ordinary error that becomes a 5xx reply is logged once as `request failed` after the error handler resolves the status. When the `ErrorHandler` itself fails, an `error handler failed` record carries both the original `error` and `handler_error`; a panic inside it is also recorded with its stack. A failed fallback write is recorded before the connection aborts, and the access row still reports the final status.

Logging belongs to the application, not to the HTTP layer. Luna writes through the standard library's `log/slog`, so a handler logs with `slog.InfoContext(c.Req.Context(), ...)` or `c.Logger()` and no module carries its own logger: REST error and panic reports, the application services graph and any future database, cache or queue package all share the process logger.

`luna.Options.Logger` overrides `Config.Log` outright when supplied; the two never both apply. `Run` installs the resulting logger as `slog.Default`, `New` and `Serve` leave the process logger untouched, and `rest.New` never changes it either. An application embedded through `Serve` therefore keeps its host's logging, while `luna.Runtime.Logger` still returns the application logger for code that runs outside a request.

`Run` also logs its own failures — a failed listen or an abnormal server exit — at error level before returning the error, so the application only has to choose an exit code. Note that `slog.SetDefault` routes the standard library `log` package through the same handler at info level, so `log.Fatal` would report a startup failure as an info record; use `slog.Error` or the returned error instead.

### Access log and request ID

Both features default to off. Enable either independently in `Configure`.

```go
c.REST.RequestID = true
c.REST.AccessLog = true
c.REST.AccessLogLevel = slog.LevelInfo
```

Standalone kernels use the same fields on `rest.Config`. The access level
defaults to INFO and is independent of `App.Env`. The kernel times the request
only when the logger accepts that level. It records the final status and size
after the response is written.

With request IDs disabled the kernel skips generation and header propagation.
When enabled, the kernel establishes the ID before `Scope`. A valid incoming
`X-Request-Id` (1–128 characters from `A-Z`, `a-z`, `0-9`, `-`, `_`, `.`, `:`)
is preserved; an absent or unusable value is replaced with a random 32-character
lowercase hexadecimal ID.

The ID is available as `c.Req.ID()` and `rest.RequestID(ctx)`, and is written to
the response's `X-Request-Id` header unless the handler has already set a
non-empty value. Changing the request context with `c.Req.SetContext` or
`Kernel.Scope` preserves the ID. Access records include the ID when present.
A logger assembled through `luna.New` wraps the final `slog.Handler` with a
request-ID source, so every record logged with the request's context through
the application logger carries `request_id`; a handler that already had
`log.Handler` sources keeps them and the sources are merged. A standalone
`rest.Kernel` adds `request_id` to its own access records directly; wrap its
logger with a source to give other records the same field:

```go
logger := slog.New(log.Handler(inner, func(ctx context.Context) []slog.Attr {
	if id := rest.RequestID(ctx); id != "" {
		return []slog.Attr{slog.String("request_id", id)}
	}

	return nil
}))
```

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
log.Handler(inner, source)                                  // source: func(context.Context) []slog.Attr
log.Handler(log.Handler(inner, first), second)              // merges sources, keeping the existing handler
log.Without(ctx, "plan")                                    // drops one key
log.Value(ctx, "tenant")                                    // slog.Value, ok
log.Attrs(ctx)                                              // copy, in first-added order
```

Context attributes always land at the top level of the record, so `slog.WithGroup("billing")` nests only the attributes of that call. Sources are evaluated in registration order, followed by values added with `log.With`; when two sources return the same key, the earlier value stays. At the top level of a record, a call-site attribute with the same key wins over both. Inside a group, source and context attributes remain at the top level and may share keys with grouped record attributes. Deduplication only inspects named top-level attributes of the record: attributes pre-bound with `Logger.With` and keys inside anonymous groups stay as they are. Values that must travel with the context but never reach log output use `log.WithHidden(ctx, "impersonator", id)` and read back with `log.Hidden[int64](ctx, "impersonator")`; a value of another type converts through JSON, so an `int` stored by one layer reads as the `int64` another layer asks for.

`luna.Options.Logger` overrides `Config.Log` outright when supplied; the two never both apply, and its handler is wrapped the same way so context attributes work either way.

## Application services

Pass dependencies directly to handler constructors where practical. Configure
`Options.Services` to share a graph through the request context. The application
installs no service scope when the builder is omitted.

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

`Options.Services` builds an application value once at startup — in `Run`, `Serve`, or the first direct `ServeHTTP` call — after route compilation succeeds, and publishes it to every request through the request scope read by the typed `ServicesOf`. Nothing is stored in a package variable and nothing is rebuilt per request: a handler pays one type assertion and, when the application does not use services, nothing at all.

`luna.Runtime` is what a constructor may use while the graph is being built: `Logger` (the application logger), `Config` (the resolved `luna.Config`) and `OnShutdown`. Hooks run once, after the server stops and in reverse registration order, so a service that depends on another is torn down first; `Shutdown` passes its context, and `Close` supplies a fresh one bounded by `Config.ShutdownTimeout`. A failing hook never hides the others, and every failure is joined into the shutdown result.

A build failure is permanent: `Run`, `Serve`, and direct `ServeHTTP` report it instead of serving a half-configured application. Shutdown hooks registered before a failed service build are run during cleanup, and if listening fails after services were built, their shutdown hooks are run as well. Keep the framework's serializable settings in `rest.Config` and the application's own configuration inside its services value; the two layers stay separate.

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

`luna.New(options...)`, `luna.Run(options...)`, and `luna.Main(options...)` accept zero or one `Options`. On an `App`, `Run(addr...)` and `RunContext(ctx, addr...)` accept zero or one listen address; a non-empty single address overrides `Config.Server.Host` and `Port`. Passing more than one address returns an error. `New` builds configuration, the router, middleware, error policy, and the logger but defers route compilation and service construction; `Run`, `Serve`, and the first direct `ServeHTTP` call perform that preparation once. A startup failure is sticky: later calls return the same failure and serve 503 through direct `ServeHTTP`. `New` itself returns `*App`; invalid options are reported when startup runs.

Route compilation precedes optional service construction so declarations cannot acquire service resources for a server that never started. The kernel receives the fully compiled handler with global middleware already wrapped around it, and the router and kernel do not reference each other. A `Kernel` assembled as a struct literal uses the same execution path; if `Handler` is nil it answers 404.

## Performance

Each pooled context owns its ServeMux probe. To measure dispatch, middleware,
binding, streaming and error paths with and without request IDs, run

```sh
go test ./rest -run '^$' -bench '^BenchmarkCore' -benchmem -count 5
```

The shipped in-process benchmarks compare REST core requests with the equivalent
bare `http.ServeMux` handler for static text, path parameters, and JSON, including
allocation counts:

```sh
go test ./rest -run '^$' -bench 'Benchmark(StaticText|ServeMuxStatic|ParamText|ServeMuxParamText|ParamJSON|ServeMuxParamJSON)$' -benchmem
```

Use repeated `-count` runs and isolate the machine before treating a result as a
ratio. The benchmarks cover probe and `Context` reuse on a single goroutine; run
the race detector and concurrent request tests for safety under parallel load.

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

`Kernel` implements `http.Handler`. A `Router` compiles every registered route into
a private `http.ServeMux` and returns a `Handler` backed by an internal dispatcher;
the kernel receives that compiled handler at startup. Each `rest.Pattern` becomes
the corresponding ServeMux pattern, so routing, method selection, trailing-slash
redirects, and `{name}` / `{name...}` path values keep the standard library's
semantics instead of a parallel implementation. The dispatcher preserves `Allow`
for 405 replies and `Location` plus status for redirects, translates misses into
Luna errors, and applies route middleware, limits, and timeouts after a match.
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

A library host that owns its own server can use the router and kernel directly:

```go
router := rest.NewRouter()
router.Get("/health", health)

handler, err := router.Handler()
if err != nil {
	return err
}

kernel := &rest.Kernel{Handler: handler}

return http.ListenAndServe(":8080", kernel)
```

`Router.Handler` validates declarations, duplicate names, handlers, and middleware,
then compiles and freezes the table; registering or recompiling after that is a
programming error. For small services, `rest.New(options...)` accepts zero or one
`Options` and builds this same router-plus-kernel pipeline with sensible defaults.
A second `Options` argument or invalid configuration panics at construction.
`rest.Options.Routes` registers module routes while the kernel is built, and
`rest.Kernel` exposes `Config`, `Errors`, `Logger`, `Proxies`, `Views`, `Files`, and
`Scope` as fields for hosts that assemble the components themselves.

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
ownership of the phase, status, and size that the kernel's access log reports.

## Check

```sh
go test -race ./...
go vet ./...
```
