package luna

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"

	"github.com/Cappucci-no/luna/rest"
)

// An App wraps a REST engine with application services, logging, and lifecycle.
// Routing methods are promoted from the embedded Engine.
type App struct {
	*rest.Engine

	logger          *slog.Logger
	config          Config
	builder         ServicesBuilder
	services        any
	server          *http.Server
	startupErr      error
	buildOnce       sync.Once
	shutdownMu      sync.Mutex
	shutdownDone    chan struct{}
	shutdownStarted bool
	shutdownErr     error

	hooksMu      sync.Mutex
	hooks        []func(context.Context) error
	hooksDone    chan struct{}
	hooksStarted bool
	hooksErr     error
}

// An Options configures an application. Configure receives fresh default settings.
// Rest defaults to rest.New(), and Logger overrides Config.Log when set.
type Options struct {
	Configure func(*Config)

	Rest *rest.Engine

	Services ServicesBuilder
	Logger   *slog.Logger
}

// New assembles an application without listening or building services.
// Startup runs once in Run, Serve, or the first ServeHTTP call.
// It panics if given more than one Options.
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

	logger, logErr := buildLogger(cfg, opts.Logger)
	engine := opts.Rest
	if engine == nil {
		engine = rest.New()
	}

	app := &App{
		Engine:     engine,
		logger:     logger,
		config:     cfg,
		builder:    opts.Services,
		startupErr: errors.Join(cfg.Server.validate(), logErr),
	}
	app.server = &http.Server{
		Handler:           app,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	return app
}

// Run assembles an application and serves until SIGINT or SIGTERM.
//
//	err := luna.Run()
func Run(options ...Options) error {
	return New(options...).Run()
}

// Main runs an application until SIGINT or SIGTERM and exits on failure.
//
//	luna.Main()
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
	return app.logger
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

// ServeHTTP prepares the application and serves a request with its services.
// A startup failure answers 503 Service Unavailable.
//
//	app.ServeHTTP(w, r)
func (app *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := app.prepare(); err != nil {
		app.logger.ErrorContext(r.Context(), "application unavailable",
			"method", r.Method, "path", r.URL.Path, "error", err)
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}

	if app.services != nil {
		r = r.WithContext(context.WithValue(r.Context(), servicesKey{}, app.services))
	}

	app.Engine.ServeHTTP(w, r)
}

func (app *App) prepare() error {
	app.buildOnce.Do(func() {
		defer func() { app.builder = nil }()

		if app.startupErr != nil {
			app.startupErr = fmt.Errorf("luna: application startup: %w", app.startupErr)
			return
		}

		// Compile routes before services so a declaration error acquires no resources.
		if _, err := app.Engine.Router.Handler(); err != nil {
			app.startupErr = err
			return
		}

		if err := app.buildServices(); err != nil {
			app.startupErr = errors.Join(err, app.cleanup())
			return
		}
	})

	return app.startupErr
}

// cleanup gives hooks a deadline when no caller supplied a shutdown context.
func (app *App) cleanup() error {
	ctx, cancel := app.shutdownContext(context.Background())
	defer cancel()

	return app.runShutdownHooks(ctx)
}

func (app *App) runShutdownHooks(ctx context.Context) error {
	app.hooksMu.Lock()
	if !app.hooksStarted {
		app.hooksStarted = true
		hooks := app.hooks
		app.hooks = nil
		done := make(chan struct{})
		app.hooksDone = done
		go func() {
			defer close(done)

			for i := len(hooks) - 1; i >= 0; i-- {
				if err := hooks[i](ctx); err != nil {
					app.hooksErr = errors.Join(app.hooksErr, err)
				}
			}
		}()
	}
	done := app.hooksDone
	app.hooksMu.Unlock()

	select {
	case <-done:
		return app.hooksErr
	case <-ctx.Done():
		return ctx.Err()
	}
}
