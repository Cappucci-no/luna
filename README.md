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
app := luna.New(luna.Options{}) // embeds *rest.Mux

app.Prefix("/api").Middleware(auth).Group(func(api *rest.Router) {
	api.Get("/users/{id}", showUser).Name("users.show")
	api.Post("/users", storeUser)
})
```

Patterns follow `http.ServeMux`: `/{$}` matches only the root, `/docs/` matches a subtree, `{id}` matches one segment, `{path...}` captures the remainder, and GET also matches HEAD.

- `Options.Middleware` applies to every matched route; engine-owned 404/405 replies do not run middleware.
- `Router.Middleware` returns an independent scope; only routes registered through it receive those middleware. Discarding the return value registers nothing.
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
		c.Addr = ":9090"
	},
	REST: rest.Options{
		Engine: fast.New,
		Config: func(c *rest.Config) {
			c.MaxBodyBytes = 8 << 20
		},
		Renderer: renderer,
		Logger:   logger,
	},
})
```

```go
type Config struct {
	MaxBodyBytes              int64 `yaml:"max_body_bytes"`
	MultipartMemory           int64 `yaml:"multipart_memory"`
	DisallowUnknownJSONFields bool  `yaml:"disallow_unknown_json_fields"`
}
```

`Config` receives `DefaultConfig()` and may set explicit zero values. A zero `MaxBodyBytes` disables the limit; a positive value limits every request body, including form and multipart uploads, and `MultipartMemory` is the in-memory threshold for multipart files.

Runtime dependencies live directly on `rest.Options`: `IPResolver` maps a remote address to a client address, `Files` selects the `fs.FS` used by `File`/`Download` (otherwise the OS path is used), `Renderer` is required before `Render`, and a nil `Logger` falls back to `slog.Default`. `Options.Engine` selects the engine (see Engine).

## Server lifecycle

```go
app := luna.New(luna.Options{
	Config: func(c *luna.Config) { c.Addr = ":9090" },
})
app.Get("/health", health)
return app.Run()
```

`Run` listens and handles SIGINT/SIGTERM. `Serve(ctx, listener)` serves an existing listener and drains on context cancellation. `Shutdown(ctx)` performs one shared graceful drain; `Close` stops immediately by closing the engine's listeners and connections without waiting for active handlers. Construction performs no I/O.

## Engine

```sh
go.mod                core module: luna, rest, rest/engine, rest/engine/native, validation
rest/engine/fast/     fasthttp + an owned routing tree, its own module
examples/fast/        runnable fast example, its own module
go.work               local workspace over the three modules
```

`rest/engine` imports nothing from `rest`; `rest` imports `rest/engine`; each
implementation imports both. That direction is what keeps the core independent of
any one engine, and it is why `fast` can live outside the core module:

```
fast ──▶ engine ◀── rest ◀── luna        (core, zero third-party dependencies)
  └────▶ luna
```

The core `go.mod` carries no `require` and no `replace`:

```sh
# go.mod
module github.com/Cappucci-no/luna

go 1.27
```

`fast` declares its own dependencies and names the core it builds against:

```sh
# rest/engine/fast/go.mod
require (
	github.com/Cappucci-no/luna v0.1.0        # the released core
	github.com/valyala/fasthttp v1.83.0
)
```

Local paths live only in `go.work`, never in a `go.mod`:

```sh
# go.work
use (
	.
	./rest/engine/fast
	./examples/fast
)

replace (
	github.com/Cappucci-no/luna v0.1.0 => .
	github.com/Cappucci-no/luna/rest/engine/fast v0.1.0 => ./rest/engine/fast
)
```

The versioned `replace` entries are required, not cosmetic: a workspace `use`
does not satisfy a versioned `require` by itself. As soon as a module has a
third-party dependency, Go builds the full module graph and asks for the
`go.mod` of `github.com/Cappucci-no/luna@v0.1.0`; with only `use`, that lookup
goes to the network and fails for an unpublished version. Pointing the published
version at the working copy in `go.work` keeps every `go.mod` clean and gives one
place to update.

Each module is built and tested on its own:

```sh
go test ./...                      # core module; skips the nested modules
go test -C rest/engine/fast ./...  # engine module
go build -C examples/fast ./...    # example module
```

Release check: close the workspace and prove the core really stands alone.

```sh
GOWORK=off go list -m all          # only github.com/Cappucci-no/luna
GOWORK=off go test ./...
```

`go mod tidy` inside a nested module needs the released version to exist; while
unreleased, run it with a temporary local `replace` and drop the line afterwards.

`examples/fast` runs the whole application on the fast engine; the wiring is the
same one line shown under Engine below.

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

`Options.Engine` is a plain callback, shaped like the other options: it builds the
engine, and the Mux registers the routes on it, so an engine constructor takes no
arguments and a package's `New` drops straight into the field:

```go
app := luna.New(luna.Options{
	REST: rest.Options{Engine: fast.New}, // native.New is the default
})
```

The Mux calls the engine builder once, on the first `Engine()` request, then hands
every registered route to `Handle`. Engine construction and route registration
failures are reported once and retained; a failed engine is closed and never
published. A Mux without an engine builder reports `rest.ErrNoEngine`;
`luna.New` fills in `native.New`, so an application gets the standard engine
without configuring anything.

## Engine capabilities

The core contracts only cover what every engine must do: read a request, write a
response. Everything else is an optional capability the core asserts on the request
reader or response writer it was handed, never a native accessor in the public API:

| Capability      | Core method   | `native`      | `fast`           | Missing |
| --------------- | ------------- | ------------- | ---------------- | ------- |
| `FileServer`    | `c.File`      | full (ranges) | full via adapter | `ErrNotSupported` |
| `HandlerRunner` | `WrapHandler` | yes           | yes via adapter  | `ErrNotSupported` |
| `Flusher`       | `c.Flush`     | yes           | no               | `ErrNotSupported` |
| `FormParser`    | form binding  | yes           | yes              | `ErrNotSupported` |
| `BodyLimiter`   | `Config.MaxBodyBytes` | yes  | yes (server pre-read) | initialization error |

A capability implementation owns its native handling — ranges, conditional
requests and HEAD for files, status and size tracking for wrapped handlers — while
`Response` keeps ownership of the response phase, status and size. Native
handlers and file serving receive `Response.HTTPWriter()`, a constrained
`http.ResponseWriter` that mutates the pending header map and routes status,
body and flush operations through `Response`.

`fast` routes with the same `http.ServeMux` pattern syntax, precedence and
conflict rules as `native`, including trailing-slash redirects and GET/HEAD
handling. Internally it uses a Fiber-style lookup index — per-method buckets
keyed by the first three bytes of the static path prefix, with global-route
fallback — instead of the core router's tree. Fast multipart parsing honors
`rest.Config.MultipartMemory` and removes temporary upload files when the
request finishes.

`fast.New` uses the default transport settings. `fast.NewEngine` also accepts
`func(*fast.Config)` options for `ReadTimeout`, `WriteTimeout`, `IdleTimeout`,
and `ReadBufferSize`; negative values are rejected. Use it directly as an
engine factory when those transport settings are needed:

```go
Engine: func() (engine.Engine, error) {
	return fast.NewEngine(func(c *fast.Config) {
		c.IdleTimeout = 2 * time.Minute
	})
},
```

## Check

```sh
go test -race ./...
go vet ./...
```