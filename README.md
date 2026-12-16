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
c.Req.SetContext(ctx) // replaces the context Context returns; nil is ignored
c.Req.FormValue("name")
c.Req.FormFile("upload")
c.Req.Bind[CreateUser]()
c.Req.Validate[CreateUser]()
```

`Request` is the REST core's view over the engine's `RequestReader` (`rest/engine`):
it does not embed `*http.Request` and exposes no `URL`, `Pattern`, or native request
value. `Body()` returns an `io.Reader`; when the engine applies a positive
`Config.MaxBodyBytes` at its request boundary, reads past the limit fail and binding
maps that failure to 413. Anything an
engine offers beyond this surface is reached through an optional capability (see
Engine capabilities), never through a native request accessor.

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

Standard-library handlers adapt through `rest.WrapHandler(http.Handler)` or `rest.WrapHandlerFunc(http.HandlerFunc)`; `Router.Handle` and `Router.HandleFunc` register them directly. The serving engine must implement `HandlerRunner`. `StreamFunc` receives the `Response` itself and writes through it; `Flush` sends buffered output when the engine implements `Flusher` and otherwise returns `rest.ErrNotSupported`.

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
type ErrorHandler func(c *rest.Context, err error)
```

A handler returns any unhandled error; the Mux passes it to the `ErrorHandler`. The default handler only trusts framework HTTP errors (bad request, not found, method not allowed, unsupported media type, timeout, too large), otherwise it logs and emits a generic 500:

```json
{"message":"Internal Server Error"}
```

```go
app.SetErrorHandler(func(c *rest.Context, err error) {
	var status interface{ StatusCode() int }
	if errors.As(err, &status) {
		c.Status(status.StatusCode()).JSON(map[string]string{"message": "custom"})
		return
	}
	rest.DefaultErrorHandler(c, err)
})
```

`SetErrorHandler(nil)` restores the default. Handler, middleware, response-write and
error-handler panics are recovered and logged with the panic value and stack; while
the response is uncommitted the default error handler renders a 500. `http.ErrAbortHandler`
is forwarded to the server so it aborts the connection. A business error after a
response is committed is logged without replacing the reply; a panic or write
failure after commitment aborts the connection so a partial reply cannot continue.

## Routing

```go
app := luna.New() // embeds *rest.Mux

app.Prefix("/api").Middleware(auth).Group(func(api *rest.Router) {
	api.Get("/users/{id}", showUser).Name("users.show")
	api.Post("/users", storeUser)
})
```

Patterns follow `http.ServeMux`: `/{$}` matches only the root, `/docs/` matches a subtree, `{id}` matches one segment, `{path...}` captures the remainder, and GET also matches HEAD.

- `Options.Middleware` applies to every matched route; engine-owned 404/405 replies do not run middleware.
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
- Register routes before the first `Engine()` call (or before serving); registering after the route set is frozen panics.

`Router` also provides `Handle`/`HandleFunc` for standard `http.Handler` values; the serving engine must implement `HandlerRunner`.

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
Each source also has a pair: `BindJSON[T]()`/`BindJSONInto(&v)`,
`BindXML`, `BindForm`, `BindQuery`, `BindPath`, `BindHeader`, `BindCookie`.
`BindForm`/`BindFormInto` (and `FormValue`/`FormFile`) accept only
`application/x-www-form-urlencoded` and `multipart/form-data`; any other Content-Type
reports 415 instead of silently binding nothing.

The generic method returns the zero value of `T` together with a non-nil error, so
check `err` before using the value. Both forms share one binding engine. Text
binding takes a struct with explicit source tags and supports strings, bools,
integers, floats, pointers, slices, and `encoding.TextUnmarshaler`. Missing fields
keep their value.

`MaxBodyBytes` is applied once by an engine implementing `BodyLimiter` at its request
boundary; JSON and XML read through that bounded `Request.Body()`. Form and multipart
parsing goes through the engine's `FormParser`, which receives only `MultipartMemory`
and reuses the already bounded body. An engine that does not implement `FormParser`
reports `rest.ErrNotSupported` (500 through the default error handler), not a
client-facing 415.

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
	Config: func(c *luna.Config) {
		c.Server.Addr = ":9090"
		c.HTTP.MaxBodyBytes = 8 << 20
	},
	Renderer: renderer,
})
```

```go
type Config struct {
	MaxBodyBytes              int64 `yaml:"max_body_bytes"`
	MultipartMemory           int64 `yaml:"multipart_memory"`
	DisallowUnknownJSONFields bool  `yaml:"disallow_unknown_json_fields"`
}
```

`Config` is `{Server ServerConfig; HTTP rest.Config; Log LogConfig}` and receives
`DefaultConfig()`, so one callback owns the server address, the whole request
policy and logging; `Config.HTTP` is the only source of `rest.Config`, which keeps
request policy out of the composition options. It may set explicit zero values. A zero `MaxBodyBytes` disables the limit; a positive value limits every request body, including form and multipart uploads, and `MultipartMemory` is the in-memory threshold for multipart files.

Runtime dependencies are flat fields of `luna.Options` and of the `rest.Options` a standalone core builds: `IPResolver` maps a remote address to a client address, `Files` selects the `fs.FS` used by `File`/`Download` (otherwise the OS path is used), and `Renderer` is required before `Render`. `rest.Options.Engine` is the engine factory for a core used without `luna`; an application never sets it, because its constructor carries the engine (see Engine). REST carries no logger; see Logging.

## Logging

```go
app := luna.New(luna.Options{
	Config: func(c *luna.Config) {
		c.Log.Level = slog.LevelDebug
		c.Log.Format = "json"
	},
})
```

```go
type LogConfig struct {
	Level  slog.Level `yaml:"level"`
	Format string     `yaml:"format"` // "text" (zero value), "json", or "pretty"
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

One failure produces one diagnostic record plus the access row that reports what the client received: the recovery boundary logs the cause and stack, and the reply path does not log the same failure again. A business error, an `ErrorHandler` that fails, and a failed response write each still record their own cause, because each is reported in exactly one place.

Logging belongs to the application, not to the HTTP layer. Luna writes through the standard library's `log/slog`, so a handler logs with `slog.InfoContext(c.Req.Context(), ...)` and no module carries its own logger: REST error and panic reports, the application services graph and any future database, cache or queue package all share the process logger.

`luna.Options.Logger` overrides `Config.Log` outright when supplied; the two never both apply. `Run` installs the resulting logger as `slog.Default`, `New` and `Serve` leave the process logger untouched, and `rest.New` never changes it either. An application embedded through `Serve` therefore keeps its host's logging, while `luna.Runtime.Logger` still returns the application logger for code that runs outside a request.

`Run` also logs its own failures — a failed listen or an abnormal engine exit — at error level before returning the error, so the application only has to choose an exit code. Note that `slog.SetDefault` routes the standard library `log` package through the same handler at info level, so `log.Fatal` would report a startup failure as an info record; use `slog.Error` or the returned error instead.

### Access log

The framework records each completed request itself, because only the REST core knows the status a request actually sent — including a status an `ErrorHandler` produced — and it also runs while a request aborts:

```go
Config: func(c *luna.Config) {
	c.HTTP.AccessLog.Enabled = true
	c.HTTP.AccessLog.SkipPaths = []string{"/health"}
},
```

```go
type AccessLog struct {
	Enabled   bool     `yaml:"enabled"`
	SkipPaths []string `yaml:"skip_paths"`
}
```

The record is written once the reply is final, at `INFO` below 400, `WARN` for a 4xx and `ERROR` for a 5xx. It carries `method`, `path`, `status` and `duration_ms`, plus `route` when the matched pattern differs from the path, `size` when a body was sent, and every attribute the request context carries through `log.With` — so a request id added by middleware appears without the framework knowing that middleware. A request aborted before it declared a status is recorded as 500.

Requests an engine answers before reaching a route — unmatched paths, wrong methods, redirects — never enter the pipeline and are not recorded; register a route for them when they must appear.

### Request context

`log` attaches key-value pairs to a request's context, and the logger's handler is wrapped so every record written with that context carries them — including the records REST writes when a handler fails or a panic is recovered:

```go
func Tenant(c *rest.Context, next rest.Handler) error {
	tenant, _, _ := strings.Cut(c.Req.Host(), ".")
	c.Req.SetContext(log.With(c.Req.Context(), "tenant", tenant))

	return next(c)
}
```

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

`luna.Runtime` is what a constructor may use while the graph is being built: `Logger` (the application logger), `Config` (the resolved `luna.Config`) and `OnShutdown`. Hooks run once, after the engine stops and in reverse registration order, so a service that depends on another is torn down first; `Shutdown` passes its context, and `Close` supplies a fresh one bounded by `Config.ShutdownTimeout`. A failing hook never hides the others, and every failure is joined into the shutdown result.

A build failure is permanent: `Run` and `Serve` return it instead of serving a half-configured application. Keep the framework's serializable settings in `rest.Config` and the application's own configuration inside its services value; the two layers stay separate.

## Server lifecycle

```go
app := luna.New(luna.Options{
	Config: func(c *luna.Config) { c.Server.Addr = ":9090" },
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

`Run` listens on `Config.Server.Addr` and handles SIGINT/SIGTERM. `Shutdown(ctx)` performs one shared graceful drain; `Close` stops immediately by closing the engine's listeners and connections without waiting for active handlers. Construction performs no I/O. A library never calls `os.Exit`, so `Run` returns its error and `Main` — the function that says it exits — is the only thing that terminates the process.

## Engine

One engine ships: `native`, on `net/http`. The core module therefore has no
`require` and no `replace`, and the whole repository builds as one module:

```sh
go.mod                core module: luna, log, rest, rest/engine, rest/engine/native, validation
go.work               local workspace over the single module
```

`rest/engine` imports nothing from `rest`; `rest` imports `rest/engine`; the
implementation imports both. That direction is what keeps the contract independent
of any one implementation, and it is the seam a third-party engine attaches to —
one that carries its own `go.mod` and its own transport dependency:

```
native ──▶ engine ◀── rest ◀── luna        (zero third-party dependencies)
              │                  │
              └────▶ log ◀───────┘ (stdlib only)
```

Because the core requires nothing, the repository needs no nested modules:

```sh
go test ./...                 # everything, from the root
go build ./examples/hello
```

Release check: close the workspace and prove the module stands alone.

```sh
GOWORK=off go list -m all     # only github.com/Cappucci-no/luna
GOWORK=off go test ./...
```

`examples/hello` runs the whole application on the default engine.

```go
package engine

type Engine interface {
	Handle(pattern Pattern, ep Endpoint)
	Serve(listener net.Listener) error
	Shutdown(ctx context.Context) error
	Close() error
}

type Endpoint func(w ResponseWriter, r RequestReader)
```

`ResponseWriter` exposes both `Write([]byte)` and `WriteString(string)`, so string
replies stay on the engine's string path instead of being copied into a byte
slice. `RequestReader` returns owned strings from `Method`, `Path`, and `Param`;
an engine may reuse its request buffers after the endpoint returns.

An application never selects an engine: `luna.New` carries `native.New`, so
`luna.New()` and `luna.Run(...)` serve on `net/http` with no configuration.
`luna.NewWithEngine(factory engine.Factory, options ...luna.Options)` is the
extension point for an engine that lives in its own module:

```go
app := luna.NewWithEngine(func() (engine.Engine, error) {
	return myengine.New() // a module with its own go.mod
})
```

Keeping the contract that narrow is deliberate: it costs one interface hop on the
request path and buys the ability to replace the transport without touching the
REST core, while the shipped default stays a plain `net/http` server. The work a
second engine implies — protocol parity, uploads, cancellation, streaming,
`http.Handler` compatibility, HTTP/2 — is real, so it stays opt-in rather than
being maintained in parallel by default.

The Mux calls the factory once, on the first `Engine()` request, then hands every
registered route to `Handle`. Engine construction and route registration failures
are reported once and retained; a failed engine is closed and never published. A
Mux without an engine builder reports `rest.ErrNoEngine`.

A REST core used without `luna` selects its own engine and may serve through the
standard library instead of `Engine.Serve`:

```go
mux := rest.New(rest.Options{Engine: native.New})
mux.Get("/health", health)

handler, err := mux.HTTPHandler()
if err != nil {
	return err
}

return http.ListenAndServe(":8080", handler)
```

`rest.New` accepts zero or one `Options`; a second is a programming error and
panics. `Mux.HTTPHandler` reports `rest.ErrNotSupported` unless the engine
implements `engine.HTTPServer`, and the handler serves exactly the routes
`Engine.Serve` would, so a caller uses one path or the other, never both.

## Engine capabilities

The core contracts only cover what every engine must do: read a request, write a
response. Everything else is an optional capability the core asserts on the request
reader or response writer it was handed, never a native accessor in the public API.
`native` implements all of them:

| Capability      | Core method          | `native`          | Missing             |
| --------------- | -------------------- | ----------------- | ------------------- |
| `FileServer`    | `c.File`             | full (ranges)     | `ErrNotSupported`   |
| `HandlerRunner` | `WrapHandler`        | yes               | `ErrNotSupported`   |
| `Flusher`       | `c.Flush`            | yes               | `ErrNotSupported`   |
| `FormParser`    | form binding         | yes               | `ErrNotSupported`   |
| `BodyLimiter`   | `Config.MaxBodyBytes`| yes               | initialization error|
| `HTTPServer`    | `mux.HTTPHandler()`  | yes               | `ErrNotSupported`   |

A capability implementation owns its native handling — ranges, conditional
requests and HEAD for files, status and size tracking for wrapped handlers — while
`Response` keeps ownership of the response phase, status and size. Native handlers
and file serving receive `Response.HTTPWriter()`, a constrained
`http.ResponseWriter` that mutates the pending header map and routes status, body
and flush operations through `Response`.

An engine that lacks a capability reports it as an error at the call site; nothing
is emulated and nothing is silently downgraded, which is the property that lets
another engine be added later without changing the meaning of an existing call.


## Check

```sh
go test -race ./...
go vet ./...
```
