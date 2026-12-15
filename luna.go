package luna

import (
	"sync"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine/native"
)

// App adds a managed server lifecycle to a REST Mux. It embeds the Mux, so routes
// register directly on the app. The Engine is chosen through rest.Options.Engine
// and built on the first Run or Serve; complete registration before either.
type App struct {
	*rest.Mux

	config       Config
	shutdownOnce sync.Once
	shutdownErr  error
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

	return &App{
		Mux:    rest.New(opts.REST),
		config: config,
	}
}
