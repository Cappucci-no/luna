package luna

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/Cappucci-no/luna/rest"
)

// Runtime exposes application dependencies and shutdown hooks during startup.
type Runtime interface {
	Logger() *slog.Logger

	Config() Config

	OnShutdown(hook func(context.Context) error)
}

// ServicesBuilder builds the services shared by all requests.
type ServicesBuilder func(Runtime) (any, error)

// BuildServices adapts a typed constructor for Options.Services.
//
//	builder := luna.BuildServices(services.New)
func BuildServices[T any](build func(Runtime) (T, error)) ServicesBuilder {
	return func(runtime Runtime) (any, error) {
		services, err := build(runtime)
		if err != nil {
			return nil, err
		}

		return services, nil
	}
}

type servicesKey struct{}

// buildServices runs after route compilation and before the first request.
// A builder that wires dependencies directly leaves the request scope empty.
func (app *App) buildServices() error {
	build := app.builder
	app.builder = nil
	if build == nil {
		return nil
	}

	services, err := build(app)
	if err != nil {
		return fmt.Errorf("luna: build services: %w", err)
	}

	if services != nil {
		app.kernel.Scope = func(req *rest.Request) context.Context {
			return context.WithValue(req.Context(), servicesKey{}, services)
		}
	}

	return nil
}

// ServicesOf returns the application services if they have type T.
//
//	services, ok := luna.ServicesOf[*Services](c)
func ServicesOf[T any](c *rest.Context) (T, bool) {
	services, ok := c.Req.Context().Value(servicesKey{}).(T)
	return services, ok
}
