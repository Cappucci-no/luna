package luna

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/Cappucci-no/luna/log"
	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine/native"
)

// App adds a managed server lifecycle to a REST Mux. It embeds the Mux, so routes
// register directly on the app. The Engine is chosen through rest.Options.Engine
// and built on the first Run or Serve; complete registration before either.
type App struct {
	*rest.Mux

	config       Config
	logger       *slog.Logger
	logErr       error
	builder      ServicesBuilder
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

// Options combines application settings with REST runtime dependencies.
type Options struct {
	// Config adjusts DefaultConfig before the server is created.
	Config func(*Config)
	// REST configures the Mux: request settings, middleware, error handler and
	// engine. Selecting a non-default engine is a REST decision, so it stays in
	// rest.Options rather than in the application layer; luna fills in the
	// standard net/http engine when Engine is nil.
	REST rest.Options
	// Services builds the application services once, on the first Run or Serve,
	// and hands them to every request. Handlers reach them with ServicesOf.
	Services ServicesBuilder
	// Logger overrides the logger built from Config.Log. It wins outright so the
	// two settings never both apply; the installed logger becomes slog.Default
	// for the process when Run starts.
	Logger *slog.Logger
}

// New builds an App without performing external I/O. Supplied configuration is
// copied; startup I/O failures reach Run or Serve.
func New(opts Options) *App {
	if opts.REST.Engine == nil {
		opts.REST.Engine = native.New
	}

	config := DefaultConfig()
	if opts.Config != nil {
		opts.Config(&config)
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

	return &App{
		Mux:     rest.New(opts.REST),
		config:  config,
		logger:  logger,
		logErr:  logErr,
		builder: opts.Services,
	}
}

// Run builds an App from opts and serves it until SIGINT or SIGTERM.
func Run(opts Options) error {
	return New(opts).Run()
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
