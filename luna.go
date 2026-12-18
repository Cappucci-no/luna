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

// Options configures a Luna application. Configure is the common entry point
// for module-oriented applications; the remaining fields mirror the package's
// component composition.
type Options struct {
	Config     *Config
	Configure  func(*Config)
	Routes     func(*rest.Router)
	Middleware func(*Middleware)
	Errors     func(*rest.Errors)
	Services   ServicesBuilder
	Logger     *slog.Logger
	Views      rest.Views
	Files      fs.FS
}

// New assembles configuration, router declarations, middleware configuration,
// and error mappings. It does not listen, connect to services, or compile the
// route table; those startup steps happen once in Run, Serve, or the first
// direct ServeHTTP call.
func New(options ...Options) *App {
	if len(options) > 1 {
		panic("luna: New accepts at most one Options")
	}

	var opts Options
	if len(options) == 1 {
		opts = options[0]
	}

	config := DefaultConfig()
	if opts.Config != nil {
		config = *opts.Config
	}
	if opts.Configure != nil {
		opts.Configure(&config)
	}

	router := rest.NewRouter()
	if opts.Routes != nil {
		opts.Routes(router)
	}

	var configured Middleware
	if opts.Middleware != nil {
		opts.Middleware(&configured)
	}
	global := append(rest.Chain(nil), configured.Global...)
	proxies := append([]string(nil), configured.Proxies...)

	var errorConfig rest.Errors
	if opts.Errors != nil {
		opts.Errors(&errorConfig)
	}

	logger, logErr := buildLogger(config, opts.Logger)
	trusted, proxyErr := rest.ParseProxies(proxies...)

	startupErr := errors.Join(
		logErr,
		config.Server.validate(),
		config.REST.Validate(),
		proxyErr,
		validateGlobal(global),
	)

	app := &App{
		Router:  router,
		config:  config,
		builder: opts.Services,
		global:  global,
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

func buildLogger(config Config, supplied *slog.Logger) (*slog.Logger, error) {
	var (
		logger *slog.Logger
		err    error
	)

	if supplied != nil {
		logger = slog.New(log.Handler(supplied.Handler()))
	} else {
		logger, err = config.Log.logger(os.Stderr)
		if err != nil {
			logger = slog.Default()
		}
	}
	if logger == nil {
		logger = slog.Default()
	}

	return logger.With("app", config.App.Name, "env", config.App.Env), err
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

func (app *App) Logger() *slog.Logger {
	return app.kernel.Logger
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

		if app.builder != nil {
			services, err := app.builder(app)
			if err != nil {
				cleanupCtx, cancel := app.shutdownContext(context.Background())
				cleanupErr := app.runShutdownHooks(cleanupCtx)
				cancel()
				app.startupErr = errors.Join(
					fmt.Errorf("luna: build services: %w", err),
					cleanupErr,
				)
				return
			}
			if services != nil {
				app.kernel.Scope = func(req *rest.Request) context.Context {
					return context.WithValue(req.Context(), servicesKey{}, services)
				}
			}
		}

		app.kernel.Handler = handler.Through(app.global...)
		app.global = nil
		app.builder = nil
	})

	return app.startupErr
}

type servicesKey struct{}

func (app *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := app.prepare(); err != nil {
		app.kernel.Logger.ErrorContext(r.Context(), "application unavailable",
			"method", r.Method, "path", r.URL.Path, "error", err)
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}

	app.kernel.ServeHTTP(w, r)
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
