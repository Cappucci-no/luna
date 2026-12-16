package luna

import (
	"context"
	"log/slog"

	"github.com/Cappucci-no/luna/rest"
)

// Runtime is the application surface a service constructor may use while the App
// is assembling. It stays narrow on purpose: boot-time code needs the logger, the
// resolved Config and a place to register cleanup, not the whole App.
type Runtime interface {
	// Logger returns the application logger: Options.Logger when supplied,
	// otherwise the one built from Config.Log.
	Logger() *slog.Logger
	// Config returns the resolved application settings.
	Config() Config
	// OnShutdown registers a hook that runs once, after the server stops and
	// before the process exits. Hooks run in reverse registration order so a
	// service built on another is torn down first.
	OnShutdown(hook func(context.Context) error)
}

// ServicesBuilder builds the application services once per App and returns the
// value handlers reach through ServicesOf. Building may perform I/O, so it runs
// on the first Run or Serve rather than in New.
type ServicesBuilder func(Runtime) (any, error)

// BuildServices adapts a typed constructor into a ServicesBuilder, keeping the
// concrete type out of the framework. The value is handed to Context.Business
// unchanged and is never inspected with reflection.
func BuildServices[T any](build func(Runtime) (T, error)) ServicesBuilder {
	return func(runtime Runtime) (any, error) {
		services, err := build(runtime)
		if err != nil {
			var zero T

			return zero, err
		}

		return services, nil
	}
}

// ServicesOf returns the services value built by Options.Services. The boolean
// reports whether the stored value has the requested type, so a handler reaches
// its dependencies with one type assertion and no allocation.
func ServicesOf[T any](c *rest.Context) (T, bool) {
	services, ok := c.Business().(T)
	if !ok {
		var zero T

		return zero, false
	}

	return services, true
}
