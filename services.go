package luna

import (
	"context"
	"log/slog"

	"github.com/Cappucci-no/luna/rest"
)

type Runtime interface {
	Logger() *slog.Logger

	Config() Config

	OnShutdown(hook func(context.Context) error)
}

type ServicesBuilder func(Runtime) (any, error)

func BuildServices[T any](build func(Runtime) (T, error)) ServicesBuilder {
	return func(runtime Runtime) (any, error) {
		services, err := build(runtime)
		if err != nil {
			return nil, err
		}

		return services, nil
	}
}

func ServicesOf[T any](c *rest.Context) (T, bool) {
	services, ok := c.Business().(T)
	if !ok {
		var zero T

		return zero, false
	}

	return services, true
}
