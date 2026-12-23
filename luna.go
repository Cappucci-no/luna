package luna

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"sync"

	"github.com/Cappucci-no/luna/rest"
)

// App assembles Luna's REST router, HTTP kernel, services, and lifecycle.
// Routing methods are promoted from the embedded Router so simple applications
// can register handlers directly on App without hiding the Router API.
type App struct {
	*rest.Router

	kernel       rest.Kernel
	config       Config
	builder      ServicesBuilder
	server       *http.Server
	global       rest.Chain
	startupErr   error
	buildOnce    sync.Once
	shutdownOnce sync.Once
	shutdownErr  error
	hooksOnce    sync.Once
	hooksErr     error
	hooksMu      sync.Mutex
	hooks        []func(context.Context) error
}

// Options assembles the application. Configure receives fresh default settings.
type Options struct {
	Configure func(*Config)

	Routes     func(*rest.Router)
	Middleware func(*rest.Chain)
	Errors     func(*rest.Errors)
	Proxies    []string

	Services ServicesBuilder
	Logger   *slog.Logger
	Views    rest.Views
	Files    fs.FS
}

// New assembles configuration, router declarations, middleware configuration,
// and error mappings. It does not listen, connect to services, or compile the
// route table. Startup runs once in Run, Serve, or the first ServeHTTP call.
// New leaves environment and file loading to the application.
//
//	app := luna.New()
func New(options ...Options) *App {
	if len(options) > 1 {
		panic("luna: New accepts at most one Options")
	}

	var opts Options
	if len(options) == 1 {
		opts = options[0]
	}

	cfg := DefaultConfig()
	if opts.Configure != nil {
		opts.Configure(&cfg)
	}

	router := rest.NewRouter()
	if opts.Routes != nil {
		opts.Routes(router)
	}

	var global rest.Chain
	if opts.Middleware != nil {
		opts.Middleware(&global)
	}

	var errorConfig rest.Errors
	if opts.Errors != nil {
		opts.Errors(&errorConfig)
	}

	logger, logErr := buildLogger(cfg, opts.Logger)
	trusted, proxyErr := rest.ParseProxies(opts.Proxies...)

	startupErr := errors.Join(
		cfg.Server.validate(),
		cfg.REST.Validate(),
		logErr,
		proxyErr,
		validateGlobal(global),
	)

	app := &App{
		Router:  router,
		config:  cfg,
		builder: opts.Services,
		global:  slices.Clone(global),
		kernel: rest.Kernel{
			Logger:  logger,
			Errors:  errorConfig,
			Views:   opts.Views,
			Files:   opts.Files,
			Proxies: trusted,
		},
		startupErr: startupErr,
	}
	app.kernel.Config = &app.config.REST
	app.server = &http.Server{
		Handler:           app,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(app.kernel.Logger.Handler(), slog.LevelError),
	}

	return app
}

func validateGlobal(chain rest.Chain) error {
	for i, middleware := range chain {
		if middleware == nil {
			return fmt.Errorf("luna: global middleware at index %d is nil", i)
		}
	}

	return nil
}

func Run(options ...Options) error {
	return New(options...).Run()
}

func Main(options ...Options) {
	if err := Run(options...); err != nil {
		slog.Default().Error("luna: application stopped", "error", err)
		os.Exit(1)
	}
}

// Logger returns the application logger with its name and environment attached.
//
//	logger := app.Logger()
func (app *App) Logger() *slog.Logger {
	return app.kernel.Logger
}

// Config returns a copy of the resolved settings.
//
//	cfg := app.Config()
func (app *App) Config() Config {
	return app.config
}

// OnShutdown registers a hook during startup. Hooks run once in reverse order.
//
//	app.OnShutdown(func(context.Context) error { return db.Close() })
func (app *App) OnShutdown(hook func(context.Context) error) {
	if hook == nil {
		return
	}

	app.hooksMu.Lock()
	app.hooks = append(app.hooks, hook)
	app.hooksMu.Unlock()
}

func (app *App) prepare() error {
	app.buildOnce.Do(func() {
		defer func() { app.builder = nil }()

		if app.startupErr != nil {
			app.startupErr = fmt.Errorf("luna: application startup: %w", app.startupErr)
			return
		}

		// Compile before building services so a route declaration error cannot
		// leave externally acquired resources without a running server to own
		// their shutdown.
		handler, err := app.Router.Handler()
		if err != nil {
			app.startupErr = err
			return
		}

		if err := app.buildServices(); err != nil {
			app.startupErr = errors.Join(err, app.cleanup())
			return
		}

		app.kernel.Handler = handler.Through(app.global...)
		app.global = nil
	})

	return app.startupErr
}

func (app *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := app.prepare(); err != nil {
		app.kernel.Logger.ErrorContext(r.Context(), "application unavailable",
			"method", r.Method, "path", r.URL.Path, "error", err)
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}

	app.kernel.ServeHTTP(w, r)
}

// cleanup gives hooks a deadline when no caller supplied a shutdown context.
func (app *App) cleanup() error {
	ctx, cancel := app.shutdownContext(context.Background())
	defer cancel()

	return app.runShutdownHooks(ctx)
}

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
