# Luna configuration

Each `luna.New()` starts with fresh `luna.DefaultConfig()` settings. It calls
`Configure` once before assembling the server. The core reads no environment
variables or files. An explicit Run address overrides the listener address.

## Application setup

Import `github.com/Cappucci-no/luna/config/env` in the application.
Load files before starting goroutines. Paths are relative to the working
directory. Omit the Load call for deployments using only process variables.

```go
if err := env.Load(".env"); err != nil && !errors.Is(err, os.ErrNotExist) {
    return err
}

app := luna.New(luna.Options{
    Configure: func(c *luna.Config) {
        c.Server.Port = env.Int("SERVER_PORT", c.Server.Port)
    },
    Services: luna.Services(newServices),
})
return app.Run()
```

Load parses the file before setting variables. Existing process values win,
including empty strings. Earlier loads win over later ones. Expansion checks
the process first, then earlier file entries. Load changes the whole process.
Use `env.ReadFile(path)` to parse without exporting. Tests using `t.Setenv`
must run serially. Separate applications can use different Configure callbacks.

## Errors and migration

Remove Options.Env and change Configure to `func(*luna.Config)`.
Move any required mappings into that callback. The hello example below
preserves the previous key names. To use .env.testing load it explicitly.

Missing variables use the optional default or the type's zero value. String
preserves empty values and literal null. Int, Int64, Bool and Duration panic
on malformed input, including empty values. Inside Configure this happens
during New, before Run. For recoverable errors use Value or Require before
opening resources. These functions return errors directly without a shared
error collector.

```go
func newServices(rt luna.Runtime) (*Services, error) {
    endpoint, err := env.Require("BILLING_URL")
    if err != nil {
        return nil, err
    }
    timeout, err := env.Value("BILLING_TIMEOUT", 5*time.Second, time.ParseDuration)
    if err != nil {
        return nil, err
    }
    return newBillingServices(rt, endpoint, timeout)
}
```

Services receive the resolved configuration through rt.Config(). Register
cleanup with rt.OnShutdown. Builder errors trigger cleanup. Server and REST
validation failures prevent service construction. Run and Serve return startup
errors. Direct ServeHTTP reports 503. Use os.LookupEnv to check for presence.

## Moving off config/preset

The previous config/preset package and config.Env container have been removed.
Use luna.DefaultConfig() for Luna settings and the owning component's types
for service settings. The old preset defaults, automatic service mappings and
special null/empty spellings are gone. Check your port and log defaults when
migrating. Luna defaults to port 8080. The hello example chooses 8888.

For independent applications or parallel tests, pass configuration values
directly to Configure. ReadFile returns a map without exporting it. Variable
expansion still consults the process. Use literal values in fully isolated tests.

The hello app maps 21 settings directly in Configure. The first malformed
typed value stops New with a panic naming the key. Luna does not recover
configuration panics. For recoverable errors, use env.Value before calling
New and combine errors in the application if needed. Server and REST range
checks stay with their owning components.

## Environment keys in examples/hello/config.go

| Group | Keys | Format |
| --- | --- | --- |
| App | APP_NAME, APP_ENV, APP_URL | String |
| App | APP_DEBUG | Boolean |
| Server | SERVER_HOST, SERVER_PORT | Host and decimal port |
| Server | SERVER_SHUTDOWN_TIMEOUT, SERVER_BODY_TIMEOUT, REST_TIMEOUT | Whole seconds or Go durations such as 250ms and 5s |
| Capacity | SERVER_MAX_CONNECTIONS, SERVER_MAX_FILE_UPLOADS, SERVER_MAX_INPUT_VARS | Integer counts |
| REST | REST_MAX_BODY_BYTES, REST_MAX_UPLOAD_BYTES, REST_MULTIPART_MEMORY | Decimal bytes |
| REST | REST_REQUEST_ID, REST_ACCESS_LOG, REST_DISALLOW_UNKNOWN_JSON_FIELDS | Boolean |
| Logging | LOG_LEVEL, REST_ACCESS_LOG_LEVEL | slog level such as debug, info, warn or error |
| Logging | LOG_FORMAT | text, json or pretty |
