package luna

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"sync"

	"github.com/Cappucci-no/luna/log"
	"github.com/Cappucci-no/luna/rest"
)

// App adds a managed server lifecycle to a REST Mux. It embeds the Mux, so routes
// register directly on the app. The http.Server is created with the App, so
// serving and draining always share one configured instance; complete route
// registration before Run or Serve.
type App struct {
	*rest.Mux

	config       Config
	logger       *slog.Logger
	logErr       error
	builder      ServicesBuilder
	server       *http.Server
	shutdownOnce sync.Once
	shutdownErr  error

	// build publishes the single application value built by builder; hooks are
	// registered by that constructor and run once on shutdown.
	buildOnce sync.Once
	buildErr  error
	hooksOnce sync.Once
	hooksErr  error
	hooksMu   sync.Mutex
	hooks     []func(context.Context) error
}

// Options describes how an application is composed: its settings, routes,
// middleware, error handling, and the services handlers reach. The transport is
// not here: the server luna owns is net/http, so an application never has two
// ways to select one.
type Options struct {
	// Configure adjusts DefaultConfig before the server is created.
	Configure func(*Config)
	// Middleware applies to every matched route.
	Middleware func(*rest.Chain)
	// Errors registers application error mappings. Rules are matched in
	// registration order; unmatched errors use the framework default.
	Errors func(*rest.Errors)
	// Routes registers the application's routes while the App is built. It runs
	// after the Mux exists and before anything serves, so a module's own
	// func(*rest.Router) composes here unchanged.
	Routes func(*rest.Router)
	// Services builds the application services once, on the first Run or Serve,
	// and hands them to every request. Handlers reach them with ServicesOf.
	Services ServicesBuilder
	// Logger overrides the logger built from Config.Log. It wins outright so the
	// two settings never both apply; the installed logger becomes slog.Default
	// for the process when Run starts.
	Logger *slog.Logger
	// IPResolver maps a remote address to the client address the core reports.
	IPResolver rest.IPResolver
	// Files backs File and Download when non-nil; otherwise the OS path is used.
	Files fs.FS
	// Renderer renders named templates for Render.
	Renderer rest.Renderer
}

// New builds an App on net/http without performing external I/O. Supplied
// configuration is copied and Routes runs now, because registering routes touches
// no external resource; startup I/O failures reach Run or Serve. At most one
// Options is accepted; a second is a programming error and panics.
func New(options ...Options) *App {
	if len(options) > 1 {
		panic("luna: New accepts at most one Options")
	}

	var opts Options
	if len(options) == 1 {
		opts = options[0]
	}

	config := DefaultConfig()
	if opts.Configure != nil {
		opts.Configure(&config)
	}
	if err := config.Server.validate(); err != nil {
		panic(err)
	}

	logger, logErr := opts.Logger, error(nil)
	if logger == nil {
		logger, logErr = config.Log.logger(os.Stderr)
	} else {
		// A supplied logger keeps its handler and level; wrapping only adds the
		// attributes a request carries, and Handler leaves an already wrapped
		// handler alone.
		logger = slog.New(log.Handler(logger.Handler()))
	}
	if logger != nil {
		// The application's identity joins every line, so one log stream from one
		// process still says which deployment produced a record.
		logger = logger.With("app", config.App.Name, "env", config.App.Env)
	}

	// The request policy is derived once and handed to the Mux wholesale, so a
	// mutation after New cannot reach the running app and the server settings stay
	// the only place a limit is stated.
	request := config.restConfig()
	app := &App{
		Mux: rest.New(rest.Options{
			Config: func(target *rest.Config) {
				*target = request
			},
			Routes:     opts.Routes,
			Middleware: opts.Middleware,
			Errors:     opts.Errors,
			IPResolver: opts.IPResolver,
			Files:      opts.Files,
			Renderer:   opts.Renderer,
		}),
		config:  config,
		logger:  logger,
		logErr:  logErr,
		builder: opts.Services,
	}
	app.server = &http.Server{
		Handler:           app.Mux,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	if app.logger != nil {
		// net/http diagnostics and panic traces join the application log instead of
		// the standard logger, so one process has one log destination.
		app.server.ErrorLog = slog.NewLogLogger(app.logger.Handler(), slog.LevelError)
	}

	// Serving the Mux directly — a test, or a host that owns its own server —
	// performs the same startup Run does, so the business container exists no
	// matter which entry point reaches the first request.
	app.Mux.SetPrepare(app.prepare)

	return app
}

// Run builds an App from the optional Options and serves it until SIGINT or
// SIGTERM. The error is returned rather than terminating the process, because a
// library does not own the caller's exit path or its deferred cleanup.
func Run(options ...Options) error {
	return New(options...).Run()
}

// Main runs the application and terminates the process when Run reports an error.
// The name states the ownership: Main alone decides to exit, so a caller that
// wants cleanup in its own hands calls Run instead.
func Main(options ...Options) {
	if err := Run(options...); err != nil {
		slog.Default().Error("luna: application stopped", "error", err)
		os.Exit(1)
	}
}

// Logger returns the application logger: Options.Logger when supplied, otherwise
// the one built from Config.Log. Either way its handler attaches the attributes a
// request carries through package log.
func (app *App) Logger() *slog.Logger {
	return app.logger
}

// Config returns the resolved application settings.
func (app *App) Config() Config {
	return app.config
}

// OnShutdown registers a cleanup hook for the application services. A nil hook is
// ignored. The first call builds the services, so register from the service
// constructor.
func (app *App) OnShutdown(hook func(context.Context) error) {
	if hook == nil {
		return
	}

	app.hooksMu.Lock()
	app.hooks = append(app.hooks, hook)
	app.hooksMu.Unlock()
}

// prepare builds the application services once and publishes them to the Mux.
// Failure is permanent: the App cannot serve without the dependencies handlers
// expect, so Run and Serve report it instead of starting half-configured.
func (app *App) prepare() error {
	app.buildOnce.Do(func() {
		if app.logErr != nil {
			app.buildErr = app.logErr

			return
		}

		if app.builder == nil {
			return
		}

		services, err := app.builder(app)
		if err != nil {
			app.buildErr = fmt.Errorf("luna: build services: %w", err)

			return
		}

		app.Mux.SetBusiness(services)
	})

	return app.buildErr
}

// runShutdownHooks tears the services down once, in reverse registration order,
// and joins every failure so one broken hook cannot hide the others.
func (app *App) runShutdownHooks(ctx context.Context) error {
	app.hooksOnce.Do(func() {
		app.hooksMu.Lock()
		hooks := app.hooks
		app.hooks = nil
		app.hooksMu.Unlock()

		for i := len(hooks) - 1; i >= 0; i-- {
			if err := hooks[i](ctx); err != nil {
				app.hooksErr = errors.Join(app.hooksErr, err)
			}
		}
	})

	return app.hooksErr
}
