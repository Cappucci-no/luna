package luna

import (
	"sync"
	"time"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine/native"
)

// App adds a managed server lifecycle to a REST Mux. It embeds the Mux, so routes
// register directly on the app. The Engine is chosen through rest.Options.Factory
// and built on the first Run or Serve; complete registration before either.
type App struct {
	*rest.Mux

	config          ApplicationConfig
	shutdownTimeout time.Duration
	shutdownOnce    sync.Once
	shutdownErr     error
}

// Options combines application settings with REST runtime dependencies.
type Options struct {
	// Configure adjusts DefaultApplicationConfig before the server is created.
	Configure func(*ApplicationConfig)
	// REST configures the Mux: config, middleware, error handler and engine
	// factory. Selecting a non-default engine is a REST decision, so it stays in
	// rest.Options rather than in the application layer; luna fills in the
	// standard net/http engine when the factory is nil.
	REST rest.Options
	// Prefork is reserved for a later phase; the field documents the intent.
	Prefork bool
}

// New accepts zero or one Options value and performs no external I/O. Supplied
// configuration is copied; startup I/O failures reach Run or Serve.
func New(options ...Options) *App {
	var opts Options
	if len(options) != 0 {
		opts = options[0]
	}

	if opts.REST.Factory == nil {
		opts.REST.Factory = native.New
	}

	config := DefaultApplicationConfig()
	if opts.Configure != nil {
		opts.Configure(&config)
	}

	return &App{
		Mux:             rest.New(opts.REST),
		config:          config,
		shutdownTimeout: config.ShutdownTimeout,
	}
}
