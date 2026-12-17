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

type App struct {
	*rest.Mux

	config       Config
	logger       *slog.Logger
	builder      ServicesBuilder
	server       *http.Server
	shutdownOnce sync.Once
	shutdownErr  error

	buildOnce sync.Once
	startErr  error
	hooksOnce sync.Once
	hooksErr  error
	hooksMu   sync.Mutex
	hooks     []func(context.Context) error
}

type Options struct {
	Configure func(*Config)

	Middleware func(*rest.Chain)

	Errors func(*rest.Errors)

	Routes func(*rest.Router)

	Services ServicesBuilder

	Logger *slog.Logger

	IPResolver rest.IPResolver

	Files fs.FS

	Renderer rest.Renderer
}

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

		logger = slog.New(log.Handler(logger.Handler()))
	}
	if logger != nil {

		logger = logger.With("app", config.App.Name, "env", config.App.Env)
	}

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
		config:   config,
		logger:   logger,
		startErr: logErr,
		builder:  opts.Services,
	}
	app.server = &http.Server{
		Handler:           app.Mux,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	if app.logger != nil {

		app.server.ErrorLog = slog.NewLogLogger(app.logger.Handler(), slog.LevelError)
	}

	app.Mux.SetPrepare(app.prepare)

	return app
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

func (app *App) Logger() *slog.Logger {
	return app.logger
}

func (app *App) Config() Config {
	return app.config
}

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
		if app.startErr != nil || app.builder == nil {
			return
		}

		services, err := app.builder(app)
		if err != nil {
			app.startErr = fmt.Errorf("luna: build services: %w", err)

			return
		}

		app.Mux.SetBusiness(services)
	})

	return app.startErr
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
