package luna

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

// Run listens on the configured address and shuts down on SIGINT or SIGTERM.
// A normal shutdown returns nil. Applications are single-use servers.
func (app *App) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", app.server.Addr)
	if err != nil {
		return err
	}
	return app.Serve(ctx, listener)
}

// Serve owns listener. Context cancellation starts Shutdown with the configured
// timeout. An existing Shutdown retains the first caller's context.
func (app *App) Serve(ctx context.Context, listener net.Listener) error {
	served := make(chan error, 1)
	go func() { served <- app.server.Serve(listener) }()
	select {
	case err := <-served:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.Join(err, app.Close())
		}
		// Join the external Shutdown without replacing its context. After Close,
		// the server is already closed and there is nothing left to drain.
		return app.Shutdown(context.Background())
	case <-ctx.Done():
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), app.shutdownTimeout)
		defer cancel()
		shutdownErr := app.Shutdown(ctx)
		serveErr := <-served
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		return errors.Join(shutdownErr, serveErr)
	}
}

// Shutdown starts one shared drain. The first caller supplies its context;
// concurrent and later callers wait for and receive the same result.
// If that context expires, remaining connections are closed.
func (app *App) Shutdown(ctx context.Context) error {
	app.shutdownOnce.Do(func() {
		if err := app.server.Shutdown(ctx); err != nil {
			app.shutdownErr = errors.Join(err, app.Close())
		}
	})
	return app.shutdownErr
}

// Close immediately closes the managed server's listeners and connections.
func (app *App) Close() error { return app.server.Close() }
