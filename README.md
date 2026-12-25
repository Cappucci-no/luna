# Luna

A small Go web toolkit built on `net/http`: composable routing, request binding, and a deliberately asymmetric request/response API. Its core is split into a router that compiles declarations, an `Engine` that owns the HTTP lifecycle, and a `Context`/`Handler` API for application code.

Requires Go 1.27 or newer. The HTTP layer uses the standard library.

## Request and response

A handler reads the request through `c.Req` and builds the reply directly on `c`. The response state is exposed as `c.Resp`; reply modifiers declare status and headers on the reply being returned.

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
	return c.JSON(user).Status(http.StatusCreated)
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
c.Req.Bind[CreateUser](rest.DecodeOptions{DisallowUnknownJSONFields: true}) // JSON：拒绝未知字段
c.Req.FormValue("name", rest.FormOptions{MaxFields: 10, MaxFiles: 2})
```

`Request` is a view over the `*http.Request`: it exposes the values a handler needs
(`Method`, `Path`, `Param`, `Host`, `Scheme`, `ClientIP`, `Query`, `Header`, `Cookie`,
`Body`, `Context`) and keeps the raw request for standard-library interoperability.
`Param` reads `PathValue`, so captured values keep `http.ServeMux` semantics. `Body()`
returns an `io.Reader`. `limit := int64(10 << 20); c.Req.LimitBody(limit)` wraps it in
`http.MaxBytesReader`; reads past the limit fail, and binding maps that failure to 413.
Pass `middleware.BodyLimit(limit)` to `rest.New` through
`rest.Options.Middleware`.

`Context` is the response's public entry point and implements `http.ResponseWriter`. `c.Header()` returns the request's single stable `http.Header` map; `c.Cookie`, and the standard writer methods act on the response phase. Content methods return a reply value that implements `error`, so handlers can still write `return c.JSON(v)` and the reply also supports chainable modifiers:

```go
c.Header() http.Header
c.Cookie(cookie) *rest.Context
c.Resp.StatusCode() int
c.WriteHeader(code)
c.Write(p []byte) (int, error)
c.WriteString(s string) (int, error)
c.Flush()
c.FlushError() error

c.JSON(v)        // return value implements error
c.XML(v)
c.Text(s)
c.HTML(s)
c.Blob(data, contentType)
c.NoContent()
c.Redirect(location)
c.Stream(reader, contentType)
c.StreamFunc(func(*rest.Context) error)
c.File(files, name)
c.Download(files, name, filename)
```

`File` and `Download` serve from the `fs.FS` passed by the caller. A file collection
is an application asset, not a property of `rest.Options`; `os.DirFS`, `embed.FS`,
or a test filesystem can be captured directly by the handler. The standard
library's `http.ServeFileFS` owns ranges, conditional requests, and `HEAD`.

```go
assets := os.DirFS("public")

app.Get("/files/{name}", func(c *rest.Context) error {
	return c.File(assets, c.Req.Param("name"))
})
```

Reply modifiers set explicit fields on the same stable map and return the reply for chaining:

```go
return c.JSON(user).
	Status(http.StatusCreated).
	Header("X-Version", "1").
	Cookie(&http.Cookie{Name: "created", Value: "1"}).
	WithoutHeader("X-Debug")
```

`c.JSON(v).Status(201)` declares the reply status as part of building the reply. `c.Resp.StatusCode()` reads the current logical status without changing it. Status belongs to the reply being declared: a later declaration replaces the previous reply and starts from its own default status unless it sets an explicit status; an older reply's status never carries over. Direct writes through `c.WriteHeader` or `c.Write` commit immediately with `http.ResponseWriter` semantics; the first commit wins.

Content methods declare a complete reply (default status, media metadata, body or deferred producer) and replace the previous declaration. Framework defaults (`Content-Type`, `Location`, `Content-Disposition`, and the automatic `Allow` header on a 405) are written into the stable map immediately, only when that key is absent. The user's explicit choice wins over defaults regardless of order:

- A header already present before a declaration prevents that declaration from writing its default. Setting a different value afterwards overwrites the default, and the value survives a later replacement.
- Replacing a reply retracts only old defaults that are still untouched and equal to their generated value; it then applies the new reply's defaults. Explicit headers and cookies survive. `WithoutHeader` and `c.Header().Del` remove a key at that point in the sequence, so a later declaration can fill its default again.
- If a user explicitly sets a value equal to a generated default, use `reply.Header(key, value)` (or `WithoutHeader` followed by a set) to mark it as user-owned. The raw `c.Header()` map cannot distinguish an identical direct assignment from an untouched default, so a replacement can retract that default.
- When an error is normalized, its mapped or resolved status becomes the default status of the new error reply, and untouched defaults from the previous reply are retracted while user-owned headers, including a custom `Content-Type`, survive. A custom error renderer that declares its reply without an explicit status therefore keeps the resolved error status; setting reply `Status` overrides it.
- `Engine` keeps response headers already present on the incoming `http.ResponseWriter`; outer `net/http` middleware headers survive successful replies, replacements, error rendering, and recovered panics.

Declared output is written after the handler and error handling complete. `JSON` and `XML` encode at declaration time, so an encoding failure becomes a clean error reply. `StreamFunc` runs when the reply is written, except for `HEAD` and statuses that forbid a body. `204`, `205`, and `304` suppress the body and skip JSON/XML encoding. Changes after commit never reach the wire.

Standard-library handlers adapt through `rest.WrapHandler(http.Handler)`; `Router.Handle` and `Router.HandleFunc` register them directly and wrap them automatically. They receive the same `*rest.Context` as their `http.ResponseWriter`, so a wrapped handler and the framework share one header map, status, and phase. `StreamFunc` also receives `*rest.Context` and writes through it. `Flush` implements `http.Flusher` and writes any pending reply before flushing; `FlushError` returns write or flush failures.

## Errors

```go
type Handler func(c *rest.Context) error
type Middleware func(c *rest.Context, next rest.Handler) error
type ErrorHandler func(c *rest.Context, err error) error
```

Handlers return domain or application errors without choosing an HTTP status. The application maps those errors where it assembles the application:

```go
app := rest.New(rest.Options{
	Middleware: []rest.Middleware{
		middleware.Errors(func(e *rest.Errors) {
			e.Map(user.ErrNotFound, http.StatusNotFound)
			e.Map(user.ErrDuplicate, http.StatusConflict)
		}),
	},
})
```

`middleware.Errors` is an ordinary middleware around the handlers inside it. It consumes a returned error by preparing the reply from the error policy and rendering it. `Map` matches with `errors.Is`, so a wrapped domain error matches its sentinel. The first matching rule wins. Without a matching rule, `validation.Errors` becomes 422, `context.DeadlineExceeded` becomes 503, an error implementing `StatusCode() int` supplies its standard 4xx or 5xx status, request parsing failures supply 408 or 413, and every other error becomes 500.

The default renderer writes the status text as JSON:

```json
{"message":"Not Found"}
```

The message comes from `http.StatusText`, never from `err.Error()`, so persistence details and other internal causes stay out of the client reply. `Map` accepts standard 4xx and 5xx statuses; a nil target or any other status panics when the middleware is constructed. Validation failures also include the field messages. `DefaultErrorHandler` keeps a status already resolved by the policy.

`Handler` replaces the default renderer for the whole policy. It receives the original error after the mapped or resolved status has been prepared:

```go
middleware.Errors(func(e *rest.Errors) {
	e.Map(user.ErrDuplicate, http.StatusConflict)
	e.Handler(func(c *rest.Context, err error) error {
		if errors.Is(err, user.ErrDuplicate) {
			return c.JSON(map[string]string{"message": "user already exists"})
		}

		return rest.DefaultErrorHandler(c, err)
	})
})
```

The renderer receives the original error, so `errors.Is` and `errors.As` still reach its cause. Declaring `c.JSON(v)` without an explicit status keeps the resolved status; reply `Status` overrides it. Returning nil accepts the reply declared by the renderer. If none was declared, the resolved status is written with an empty body. A nil renderer or mapping target panics against the policy configuration, not while serving a request.

A renderer failure is an ordinary returned error. If it returns an error, outer middleware can observe it; an unhandled error reaching `Engine` produces the fixed safe response:

```json
{"message":"Internal Server Error"}
```

`Engine` does not recover panics. Install `middleware.Recovery` to turn a panic in an inner middleware or handler into a logged safe 500:

```go
app := rest.New(rest.Options{Middleware: []rest.Middleware{
	middleware.RequestID(),
	middleware.Logger(),
	middleware.Recovery(),
	middleware.Errors(func(e *rest.Errors) {
		e.Map(user.ErrNotFound, http.StatusNotFound)
		e.Map(user.ErrDuplicate, http.StatusConflict)
	}),
}})
```

`Recovery` logs `"request panic"` at ERROR with the panic value and stack. While the response is uncommitted it renders a fixed 500, independent of the business error policy, and returns nil so outer access logging sees 500. Place `Recovery` outside `Errors` to catch panics from both handlers and custom error renderers. After a response is committed it aborts the connection through `http.ErrAbortHandler`; that sentinel passes through unchanged and is not logged. Without `Recovery`, a panic reaches the host's HTTP server; direct in-process calls observe the panic.

The REST core has no error reporting hooks or logger. To record application errors, use a middleware inside `middleware.Errors`, or log from a custom renderer. `middleware.Logger` records the response status visible at its position in the chain. Response write failures leave an uncommitted reply on the fixed safe path and abort the connection after commitment.

## Routing

```go
app := rest.New() // *rest.Engine embeds *rest.Router

app.Prefix("/api").Middleware(auth).Group(func(api *rest.Router) {
	api.Get("/users/{id}", showUser)
	api.Post("/users", storeUser)
})
```

Patterns follow `http.ServeMux`: `/{$}` matches only the root, `/docs/` matches a subtree, `{id}` matches one segment, `{path...}` captures the remainder, and GET also matches HEAD.

- Global middleware runs before the dispatcher matches a route. It wraps matched handlers, 404s, 405s, and the standard library's trailing-slash redirects, and may end a request early. `c.Req.Param` is readable only after a route has matched.
- `Router.Middleware` returns an independent scope; only routes registered through it receive those middleware. Discarding the return value registers nothing.
- `New` consumes `rest.Options` once: assembly owns trusted proxies and global middleware. Register routes directly after construction or through modules. The first request compiles the routes and freezes declarations; an `App` compiles them during startup before building services.

```go
app := rest.New(rest.Options{
	Proxies: []string{"127.0.0.1", "10.0.0.0/8"},
	Middleware: []rest.Middleware{
		middleware.RequestID(),
	},
})

app.Get("/users", func(c *rest.Context) error { return c.JSON(listUsers(c)) })
app.Prefix("/api/v1").Group(api.Register)
```
- `Route.Middleware` adds middleware to a single route.
- Derived scopes share the route table and keep their own `Prefix`, `Host`, and `Name` attributes.
- Global middleware is validated when passed to `New`; a nil or invalid middleware panics. Route declarations are checked when compiled by `Router.Handler` or on the first request to an `Engine`. Invalid or conflicting patterns, duplicate names, nil handlers, and nil route middleware are returned as errors. Successful compilation builds the route pipelines once and freezes the table; registering or changing routes afterwards panics. A standalone `Engine` answers 503 when compilation fails and keeps returning 503 on later requests; an `App` reports the error during startup.
- Body limits are middleware, not route declarations. `middleware.BodyLimit` calls `c.Req.LimitBody`; it applies before `next`, so early readers share the same bounded body. `middleware.Timeout` derives a cooperative request context; handlers must return when it is done, and an expired context answers 503.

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
JSON decoding ignores unknown fields by default. Pass
`rest.DecodeOptions{DisallowUnknownJSONFields: true}` to `Bind`, `BindJSON`,
`BindInto`, `BindJSONInto`, `Validate`, or `ValidateInto` to reject them; the last
options value wins.
Each source also has a pair: `BindJSON[T]()`/`BindJSONInto(&v)`,
`BindXML`, `BindForm`, `BindQuery`, `BindPath`, `BindHeader`, `BindCookie`.
`BindForm`/`BindFormInto` (and `FormValue`/`FormFile`) accept only
`application/x-www-form-urlencoded` and `multipart/form-data`; any other Content-Type
reports 415 instead of silently binding nothing.
Their optional `rest.FormOptions` controls one parse: `MaxMemory` sets the multipart
memory threshold (0 uses 32 MiB), `MaxUploadBytes` caps each file, and `MaxFields`
and `MaxFiles` cap the form shape. Zero means no explicit field, file, or per-file
cap; exceeding one reports 413.

The generic method returns the zero value of `T` together with a non-nil error, so
check `err` before using the value. The `Into` methods bind in place: when an error
occurs partway through, fields already visited may hold new values, so discard or
repair the target before using it. Both forms share one binder. Text binding takes a
struct with explicit source tags and supports strings, bools, integers, floats,
pointers, slices, and `encoding.TextUnmarshaler`. Missing fields keep their value.
A `Request` belongs to one handler goroutine; its lazy query and form parsing is
not safe for concurrent use.

`c.Req.LimitBody(maxBytes)` applies `http.MaxBytesReader` once to the underlying body,
so JSON, XML, form, and multipart parsing and middleware that reads earlier all share
that bounded body. `middleware.BodyLimit` is the standard way to call it. Every parsed
temporary file is removed when the request finishes, including after a panic.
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
		c.Log.Format = "json"
	},
	Rest: rest.New(),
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
}
```

`luna.New` starts with `DefaultConfig()` and applies `Options.Configure`. Its
configuration covers application identity, the listener, connection cap, shutdown,
and logging. HTTP behavior is opt-in middleware and decoding options, not a
framework settings object. `luna.Config` has no REST subtree and a prebuilt engine
is not reinterpreted.

`rest.New(options ...Options)` accepts zero or one `rest.Options`. `Options` is the
complete assembly input for an `Engine`: `Proxies` for trusted proxies and
`Middleware` for the global chain. Trusted proxies accept IP addresses, CIDR
prefixes, and `"*"`; IPv4-mapped IPv6 addresses and prefixes match their IPv4
equivalents. An untrusted `X-Forwarded-For` is ignored, while a trusted peer chain is
walked from right to left. A malformed forwarded entry stops at the nearest verified
trusted hop instead of skipping to unverified entries on its left.

Global middleware runs in slice order, with the first entry outermost. There are no
`Engine`-level registration methods: the global chain comes from `rest.Options`.
`New` panics for more than one `Options`, a nil or invalid middleware, or an invalid
proxy entry. Middleware constructors validate their own configuration; `middleware.Errors`
builds its policy and runs the configuration callback once when the slice is built.

```go
app := rest.New(rest.Options{
	Middleware: []rest.Middleware{
		middleware.RequestID(),
		middleware.Logger(middleware.LoggerConfig{Logger: slog.Default()}),
		middleware.Recovery(middleware.RecoveryConfig{Logger: slog.Default()}),
		middleware.Errors(func(e *rest.Errors) {
			e.Map(user.ErrNotFound, http.StatusNotFound)
		}),
		middleware.Timeout(30 * time.Second),
		middleware.BodyLimit(10 << 20),
	},
})
app.Post("/uploads", handler)
```

Order expresses behavior. `Logger` outside `Recovery` and `Errors` sees the final
status those middleware produce. `Recovery` outside `Errors` catches renderer panics.
`BodyLimit` accepts positive bytes and applies at that middleware position.
`Timeout` derives a request context and leaves cancellation cooperative; a handler
must return when its context is done. The former request-body timeout, numeric limit
families, and their defaults are not framework settings. Configure form limits per
binding call with `rest.FormOptions`.

The full application accepts `luna.Options.Rest` for a prebuilt `*rest.Engine`,
`Services` for its application graph, `Logger` for the application logger, and
`Configure` for `luna.Config`.

### Environment

Use `github.com/Cappucci-no/luna/config/env` to read settings at startup.

```go
import "github.com/Cappucci-no/luna/config/env"

cfg := luna.DefaultConfig()
cfg.Server.Port = env.Int("PORT", cfg.Server.Port)

app := luna.New(luna.Options{
	Configure: func(c *luna.Config) {
		*c = cfg
	},
})
```

The typed helpers return the fallback when a key is absent and panic on an invalid
value. Use `env.Value` or `env.Require` when the caller needs an error instead.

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

Logging is an application and middleware concern. The REST core carries no logger
and writes no records. A handler logs with
`slog.InfoContext(c.Req.Context(), ...)`; a custom renderer or middleware inside
`middleware.Errors` can log returned errors with the same logger. `middleware.Recovery`
logs panics with their stack and renders a safe 500. `middleware.Logger` records access
status at its position in the chain. The application services graph uses the
application's configured logger.

`luna.Options.Logger` overrides `Config.Log` outright when supplied; the two never both apply. `Run`, `New`, and `Serve` leave the process logger untouched, and `rest.New` never changes it either. An application embedded through `Serve` therefore keeps its host's logging, while `luna.Runtime.Logger` and `app.Logger()` return the application logger for code that runs outside a request.

`Run` also logs its own failures — a failed listen or an abnormal server exit — at error level to the application logger before returning the error, so the application only has to choose an exit code.

### Access log and request ID

Request IDs and access logging are opt-in middleware from
`github.com/Cappucci-no/luna/rest/middleware`; the REST core does not generate, store,
or log IDs or timed records on its own. Put them in the engine's global middleware
chain so they also observe 404s, 405s, redirects, and recovered panics:

```go
import "github.com/Cappucci-no/luna/rest/middleware"

app := rest.New(rest.Options{Middleware: []rest.Middleware{
	middleware.RequestID(),
	middleware.Logger(middleware.LoggerConfig{Logger: slog.Default()}),
}})
```

`middleware.RequestID()` preserves a valid incoming `X-Request-Id` (1–128
characters from `A-Z`, `a-z`, `0-9`, `-`, `_`, `.`, `:`) and otherwise generates
32 lowercase hexadecimal characters with `crypto/rand`. It stores the ID in the
request context with `c.Req.SetContext`, where `middleware.RequestIDFrom` reads
it, and sets the response header `X-Request-Id`. The header name is exported as
`middleware.RequestIDHeader`.

Because the header is set through `c.Header()` before the handler runs, a handler
or later middleware can override it with `c.Header` or `reply.Header`, or remove
it with `WithoutHeader`/`Del`; an explicit choice survives normal reply
replacement. `RequestID` must run before handler code that reads the ID.

The ID is a context value owned by middleware, not a field on `rest.Request`.
Contexts derived from `c.Req.Context()` retain it, including
`c.Req.SetContext(log.With(c.Req.Context(), ...))`. Replacing the context with an
unrelated parent such as `context.Background()` discards it.

`middleware.Logger()` runs after `next` returns and logs
`"request completed"` at INFO with `method`, `path`, `status`, and
`duration_ms`; it adds `request_id` when the request has an ID and `route` when
the matched route pattern differs from the raw path. `LoggerConfig` accepts a
`*slog.Logger` and an optional `Skip func(*rest.Context) bool`; a nil logger uses
`slog.Default()`. `Logger` and `Recovery` each accept zero or one configuration
struct; passing more than one panics when constructing the middleware. `status` is the
logical response declared when the middleware regains control: it includes
normalized 404/405 replies, a recovered panic's 500, and replies replaced by
middleware inside it. Middleware outside `Logger` can still replace that
reply, so register `Logger` outside middleware whose final status it should
observe. It cannot report final wire bytes, encoding or write failures after it
returns, or streaming completeness; use a transport-level `http.Handler`
wrapper for those measurements.

A logger assembled through `luna.New` wraps the final `slog.Handler` with a
request-ID source, so every record logged with the request's context through
the application logger carries `request_id`; a handler that already had
`log.Handler` sources keeps them and the sources are merged. `Logger` adds
`request_id` to its own record directly. For middleware or services using a
separate logger, wrap
its logger with a source to give other records the same field:

```go
logger := slog.New(log.Handler(inner, func(ctx context.Context) []slog.Attr {
	if id := middleware.RequestIDFrom(ctx); id != "" {
		return []slog.Attr{slog.String("request_id", id)}
	}

	return nil
}))
```

### Request context

`log` attaches key-value pairs to a request's context, and the logger's handler
is wrapped so every record written with that context carries them — including
records written by custom error middleware, `middleware.Recovery`, and `middleware.Logger`:

```go
func Tenant(c *rest.Context, next rest.Handler) error {
	tenant, _, _ := strings.Cut(c.Req.Host(), ".")
	c.Req.SetContext(log.With(c.Req.Context(), "tenant", tenant))

	return next(c)
}
```

`SetContext` replaces the request with a shallow copy that carries the derived
context, so one value is the request's context everywhere: `c.Req.Context()`,
middleware records, and a handler registered with `WrapHandler`.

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

app := luna.New(luna.Options{Services: luna.Services(services.New)})
app.Get("/users/{id}", func(c *rest.Context) error {
	return c.JSON(services.From(c).Users.Find(c.Req.Param("id")))
})
```

`Options.Services` builds an application value once at startup — in `Run`, `Serve`, or the first direct `ServeHTTP` call — and publishes it to every request through the request context read by the typed `ServicesOf`. Nothing is stored in a package variable and nothing is rebuilt per request: a handler pays one type assertion and, when the application does not use services, nothing at all.

`luna.Runtime` is what a constructor may use while the graph is being built: `Logger` (the application logger), `Config` (the resolved `luna.Config`) and `OnShutdown`. Hooks run once, after the server stops and in reverse registration order, so a service that depends on another is torn down first; `Shutdown` passes its context, and `Close` supplies a fresh one bounded by `Config.ShutdownTimeout`. A failing hook never hides the others, and every failure is joined into the shutdown result. Hooks must honor context cancellation: if a hook ignores it, the caller returns when its context ends while that hook continues running.

A build failure is permanent: `Run`, `Serve`, and direct `ServeHTTP` report it instead of serving a half-configured application. Shutdown hooks registered before a failed service build are run during cleanup, and if listening fails after services were built, their shutdown hooks are run as well. Keep the application's own configuration inside its services value; request parsing options belong at the binding call and middleware configuration belongs to middleware.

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

`Run` listens on `Config.Server` (`Host` and `Port` joined for `net.Listen`), caps concurrently served connections at `MaxConnections`, and handles SIGINT/SIGTERM. `Shutdown(ctx)` performs one shared graceful drain, and each caller returns no later than its own context ends; `Close` stops immediately by closing the server's listeners and connections without waiting for active handlers. Construction performs no I/O. A library never calls `os.Exit`, so `Run` returns its error and `Main` — the function that says it exits — is the only thing that terminates the process.

`luna.New(options...)`, `luna.Run(options...)`, and `luna.Main(options...)` accept zero or one `Options`. On an `App`, `Run(addr...)` and `RunContext(ctx, addr...)` accept zero or one listen address; a non-empty single address overrides `Config.Server.Host` and `Port`. Passing more than one address returns an error. `New` builds the application configuration and logger, and captures an optional prebuilt `*rest.Engine` or creates `rest.New()`. It defers service construction; `Run`, `Serve`, and the first direct `ServeHTTP` call build services once. A service or application-configuration startup failure is sticky: later calls return the same failure and direct `ServeHTTP` answers 503. Invalid `luna.Config` server or log settings are startup errors. `rest.New` panics for more than one `Options`, an invalid proxy entry, or nil or invalid global middleware. Invalid route declarations are reported during startup, before services are built.

`Engine` implements `http.Handler` directly and compiles routes lazily on the first request. Successful compilation wraps the route handler with the global middleware supplied at construction and freezes the route table; later route registration or mutation panics. A compilation error answers 503 without entering middleware or handlers and keeps doing so on later requests. The compiled handler and request lifecycle are private to `Engine`. An `App` compiles routes during startup before building services, then injects optional services at the request boundary before serving.

## Performance

The shipped benchmarks compare REST core requests with the equivalent bare
`http.ServeMux` handler for static text, path parameters, JSON, and one
middleware. They run both in-process and over real HTTP with a keep-alive client,
and report allocation counts alongside latency:

```sh
go test ./rest -run '^$' -bench '^Benchmark(Engine|Stdlib)(StaticText|ParamText|ParamJSON|MiddlewareText)$' -benchmem
go test ./rest -run '^$' -bench '^BenchmarkHTTP(Engine|Stdlib)(StaticText|ParamText|ParamJSON|MiddlewareText)$' -benchmem
```

Each handler pair produces the same response and the same allocation counts.
The in-process benchmarks isolate framework overhead; the HTTP benchmarks also
include transport work and client/server scheduling. Use repeated `-count` runs
and isolate the machine before treating a result as a ratio. Run the race
detector and concurrent request tests for safety under parallel load.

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

`Engine` implements `http.Handler`. When it starts, `Router` compiles its declared
routes into a new private `http.ServeMux` and builds the middleware pipelines.
`Engine` then receives one `Handler` backed by that `http.ServeMux`. Each `rest.Pattern`
becomes the corresponding ServeMux pattern, so routing,
method selection, trailing-slash redirects, and `{name}` / `{name...}` path values
keep the standard library's semantics instead of a parallel implementation. The
dispatcher preserves `Allow` for 405 replies and `Location` plus status for
redirects, translates misses into Luna errors, and applies route middleware
after a match. Body limits and handler timeouts are cooperative middleware.
`Request` is a view over `*http.Request`, while the request-scoped `Context` is
both Luna's handler API and an `http.ResponseWriter`; a private phase machine
backs it over the transport writer, so no adapter layer sits between the core
and the transport.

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

A library host that owns its own server can use `rest.Engine` directly:

```go
app := rest.New(rest.Options{Middleware: []rest.Middleware{
	middleware.RequestID(),
	middleware.Timeout(5 * time.Second),
	middleware.BodyLimit(10 << 20),
}})
app.Get("/health", health)

return http.ListenAndServe(":8080", app)
```

On first use, the engine compiles routes once. Conflicting patterns, duplicate
names, nil handlers, and nil route middleware are returned as errors; HTTP
compilation failures produce 503, and the error stays sticky for later attempts.
A successful start freezes the route table, so registering or changing routes
afterwards panics. `New` validates global middleware and proxies immediately,
accepts zero or one `rest.Options`, and panics for a second one or invalid entries.
`Engine` embeds the open `*rest.Router`. Global middleware and trusted proxies are
supplied once through `rest.Options`; hosts do not patch request execution after
construction.

## Transport capabilities

Everything beyond reading a request and writing a response is a standard-library call
on the same `*http.Request` / writer pair rather than an optional capability:

| Behaviour          | Implementation                                                        |
| ------------------ | --------------------------------------------------------------------- |
| files and ranges   | `c.File(files, name)` / `c.Download(files, name, filename)`; wrapped `http.ServeFile` / `http.ServeFileFS` receive `c` |
| standard handlers  | `rest.WrapHandler` / `Router.Handle`; `c` is the `http.ResponseWriter`  |
| flushing           | `c.Flush()`, `c.FlushError()`, or `http.NewResponseController(c)`       |
| body limit         | `http.MaxBytesReader`, once, at the request boundary                   |
| form parsing       | `ParseForm` / `ParseMultipartForm`, then `rest.FormOptions` checks         |
| routing            | `http.ServeMux` patterns                                               |

`Context` implements `http.ResponseWriter` and `http.Flusher` directly and routes header,
status, body, and flush operations through the single response phase. Wrapped native
handlers and file serving therefore share the same stable header map and write state as
Luna replies. The standard library owns the protocol details — ranges, conditional
requests, HEAD handling — while the private response state keeps ownership of the
phase, status, and committed write. `middleware.Logger` observes the logical
status before commit; a transport-level wrapper can measure final wire bytes.

## Check

```sh
go test -race ./...
go vet ./...
```
