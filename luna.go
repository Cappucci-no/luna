package luna

import (
	"net/http"
	"sync"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

// App adds a managed server lifecycle to a REST router.
// Complete all route and middleware configuration before serving requests.
type App struct {
	*rest.Kernel

	server          *http.Server
	shutdownTimeout time.Duration
	shutdownOnce    sync.Once
	shutdownErr     error
}

var _ http.Handler = (*App)(nil)

// Options combines application settings with REST runtime dependencies.
type Options struct {
	// Configure adjusts DefaultApplicationConfig before the server is created.
	Configure func(*ApplicationConfig)
	REST      rest.Options
}

// New accepts zero or one Options value and performs no external I/O.
// Supplied configuration is copied; startup I/O failures reach Run or Serve.
func New(options ...Options) *App {
	var opts Options
	if len(options) != 0 {
		opts = options[0]
	}
	config := DefaultApplicationConfig()
	if opts.Configure != nil {
		opts.Configure(&config)
	}
	kernel := rest.New(opts.REST)
	return &App{
		Kernel: kernel,
		server: &http.Server{
			Addr:              config.Addr,
			Handler:           kernel,
			ReadTimeout:       config.ReadTimeout,
			ReadHeaderTimeout: config.ReadHeaderTimeout,
			WriteTimeout:      config.WriteTimeout,
			IdleTimeout:       config.IdleTimeout,
			MaxHeaderBytes:    config.MaxHeaderBytes,
		},
		shutdownTimeout: config.ShutdownTimeout,
	}
}
