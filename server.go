package luna

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/Cappucci-no/luna/rest/engine"
)

// Run builds the Engine, listens on the configured address, and shuts down on
// SIGINT or SIGTERM. A normal shutdown returns nil. Applications are single-use.
func (app *App) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	engine, err := app.Mux.Engine()
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", app.config.Addr)
	if err != nil {
		return err
	}

	return app.serve(ctx, engine, listener)
}

// Serve builds the Engine and serves on an existing listener until ctx is
// cancelled or the engine stops. It owns listener. Context cancellation starts
// Shutdown with the configured timeout; an existing Shutdown keeps the first
// caller's context.
func (app *App) Serve(ctx context.Context, listener net.Listener) error {
	engine, err := app.Mux.Engine()
	if err != nil {
		return err
	}

	return app.serve(ctx, engine, listener)
}

// serve runs the engine on listener and applies the shutdown policy.
func (app *App) serve(ctx context.Context, target engine.Engine, listener net.Listener) error {
	served := make(chan error, 1)
	go func() { served <- target.Serve(listener) }()

	select {
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.Join(err, app.Close())
		}

		return app.Shutdown(context.Background())
	case <-ctx.Done():
		drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), app.shutdownTimeout)
		defer cancel()

		shutdownErr := app.Shutdown(drainCtx)
		serveErr := <-served
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}

		return errors.Join(shutdownErr, serveErr)
	}
}

// Shutdown starts one shared drain. The first caller supplies its context;
// concurrent and later callers wait for and receive the same result.
func (app *App) Shutdown(ctx context.Context) error {
	app.shutdownOnce.Do(func() {
		engine, err := app.Mux.Engine()
		if err != nil {
			app.shutdownErr = err
			return
		}

		if err := engine.Shutdown(ctx); err != nil {
			app.shutdownErr = errors.Join(err, app.Close())
		}
	})

	return app.shutdownErr
}

// Close immediately closes the engine's listeners and connections.
func (app *App) Close() error {
	engine, err := app.Mux.Engine()
	if err != nil {
		return err
	}

	return engine.Shutdown(context.Background())
}
