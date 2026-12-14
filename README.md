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
c.Req.WithContext(ctx)
c.Req.Method()
c.Req.Path()
c.Req.Host()
c.Req.Scheme()
c.Req.ClientIP()
c.Req.Param("id")
c.Req.Query("page")
c.Req.QueryValues()
c.Req.Header("Accept")
c.Req.Cookie("token")
c.Req.FormValue("name")
c.Req.FormFile("upload")
c.Req.Bind[CreateUser]()
```

`Request` embeds `*http.Request`, so `c.Req.URL`, `c.Req.Body`, and `c.Req.Pattern` are available directly.

Response builders. Property methods return `*Context` so they chain before a content method; content methods return `error` so a handler can `return` the result:

```go
c.Status(code) *Context
c.Header(name, value) *Context
c.Cookie(cookie) *Context

c.JSON(v) error
c.XML(v) error
c.Text(s) error
c.HTML(s) error
c.Blob(data, contentType) error
c.Render(name, data) error
c.NoContent() error
c.Redirect(location) error
c.Stream(reader, contentType) error
c.StreamFunc(fn) error
c.File(name) error
c.Download(name, filename) error
c.ServeHTTP(handler) error
```

```go
return c.Status(201).
	Header("X-Version", "1").
	Cookie(&http.Cookie{Name: "created", Value: "1"}).
	JSON(user)
```

Property methods set the pending response. Content methods replace its body or deferred producer while keeping the status and headers already set, so `c.Status(201).JSON(v)` yields a 201 JSON reply.

`c.Header` and `c.Cookie` set explicit fields that survive into the final reply, including an error reply, so middleware can add them even after `next` returns. Framework-generated fields (`Content-Type`, `Location`, `Content-Disposition`) belong to the current declaration and are replaced along with it.

Encoding and device writes happen after the middleware returns; the Kernel runs four stages: execute, handle error, finalize, commit. `JSON`, `XML`, and `Render` encode before the first byte is written, so an encoding failure becomes a clean error response. `204`, `205`, and `304` skip the body and its encoding. Register `c.OnResponse(func(*rest.Response))` to observe the final status or add a header right before commit.

## Errors

```go
type Handler func(c *rest.Context) error
type Middleware func(c *rest.Context, next rest.Handler) error
type ErrorHandler func(c *rest.Context, err error)
```

A handler returns any unhandled error; the Kernel passes it to the `ErrorHandler`. The default handler only trusts framework HTTP errors (bad request, not found, method not allowed, unsupported media type, timeout, too large), otherwise it logs and emits a generic 500:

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

`SetErrorHandler(nil)` restores the default. Handler panics are recovered into a 500; `http.ErrAbortHandler` is forwarded to the server. Errors that occur after a response is committed are logged only.

## Routing

```go
app := luna.New() // embeds *rest.Kernel

app.Prefix("/api").Middleware(auth).Group(func(api *rest.Router) {
	api.Get("/users/{id}", showUser).Name("users.show")
	api.Post("/users", storeUser)
})
```

Patterns follow `http.ServeMux`: `/{$}` matches only the root, `/docs/` matches a subtree, `{id}` matches one segment, `{path...}` captures the remainder, and GET also matches HEAD.

- `Options.Middleware` configures global middleware for every request, including 404/405 and redirects.
- `Router.Middleware` returns an independent scope; only routes registered through it receive those middleware. Discarding the return value registers nothing.
- `Route.Middleware` adds middleware to a single route.
- Derived scopes share the route table and keep their own `Prefix`, `Host`, and `Name` attributes.

`Router` also provides `Handle`/`HandleFunc` for standard `http.Handler` values and `Routes`/`Walk` for inspection.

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

The generic method returns the zero value of `T` together with a non-nil error, so
check `err` before using the value. Both forms share one binding engine. Text
binding takes a struct with explicit source tags and supports strings, bools,
integers, floats, pointers, slices, and `encoding.TextUnmarshaler`. Missing fields
keep their value.

Framework mapping: malformed input is 400, oversized bodies 413, read timeouts 408, and an unsupported `Content-Type` 415. Unsupported binding targets are programming errors and surface as 500.

Generic methods are a Go 1.27 feature; `go.mod` requires `go 1.27`.

## Configuration

```go
app := rest.New(rest.Options{
	Configure: func(c *rest.Config) { c.MaxBodyBytes = 8 << 20 },
	Renderer:  renderer,
	Logger:    logger,
})
```

```go
type Config struct {
	MaxBodyBytes              int64 `yaml:"max_body_bytes"`
	MultipartMemory           int64 `yaml:"multipart_memory"`
	DisallowUnknownJSONFields bool  `yaml:"disallow_unknown_json_fields"`
}
```

`Configure` receives `DefaultConfig()` and may set explicit zero values. A zero `MaxBodyBytes` disables the limit. `Renderer` is required before `Render`. A nil `Logger` falls back to `slog.Default`. `Files` selects the `fs.FS` used by `File`/`Download`; otherwise the OS path is used. `Engine` replaces the routing backend.

## Server lifecycle

```go
app := luna.New(luna.Options{
	Configure: func(c *luna.ApplicationConfig) { c.Addr = ":9090" },
})
app.Get("/health", health)
return app.Run()
```

`Run` listens and handles SIGINT/SIGTERM. `Serve(ctx, listener)` serves an existing listener and drains on context cancellation. `Shutdown(ctx)` performs one shared graceful drain; `Close` stops immediately. Construction performs no I/O.

## Custom engine

```go
type Engine interface {
	http.Handler
	Handle(pattern string, handler http.Handler)
}
```

The engine must fill `PathValue` and `Pattern` on the original request, pass the original request and writer to handlers, support concurrent requests, and produce standard 404/405 (with `Allow`) and redirects. A fresh `http.ServeMux` is used when `Engine` is nil.

## Check

```sh
go test -race ./...
go vet ./...
```