package luna

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Transport constants are fixed rather than configurable. A zero ReadTimeout lets
// the request core bound body reads itself, and a zero WriteTimeout lets a handler
// decide how long a reply may take: a server-wide deadline would cut a streaming
// reply that the route explicitly allowed with Route.Timeout(0).
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	maxHeaderBytes    = 1 << 20
)

// Run listens on the configured address and shuts down on SIGINT or SIGTERM. A
// normal shutdown returns nil. Applications are single-use.
//
// Run also installs the application logger as slog.Default, because logging
// belongs to the process rather than to one module. New and Serve leave the
// process logger alone, so an embedded application keeps its host's logging.
func (app *App) Run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return app.RunContext(ctx)
}

// RunContext is Run with the caller's cancellation instead of the process
// signals, so a host that already manages signals or deadlines owns them. It
// serves until ctx is cancelled and returns the same errors Run does.
func (app *App) RunContext(ctx context.Context) error {
	if err := app.prepare(); err != nil {
		return err
	}

	slog.SetDefault(app.logger)

	addr := app.config.Server.addr()

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		app.logger.Error("listen failed", "addr", addr, "error", err)

		return err
	}

	return app.serve(ctx, listener)
}

// Serve serves on an existing listener until ctx is cancelled or the server
// stops. It owns listener. Context cancellation starts Shutdown with the
// configured timeout; an existing Shutdown keeps the first caller's context.
func (app *App) Serve(ctx context.Context, listener net.Listener) error {
	if err := app.prepare(); err != nil {
		return err
	}

	return app.serve(ctx, listener)
}

// serve runs the server on listener and applies the shutdown policy. Both nil
// and http.ErrServerClosed from Serve are normal exits; every normal exit drains
// under the configured timeout.
func (app *App) serve(ctx context.Context, listener net.Listener) error {
	served := make(chan error, 1)
	go func() { served <- app.server.Serve(limited(listener, app.config.Server.MaxConnections)) }()

	select {
	case err := <-served:
		if !normalServeExit(err) {
			app.logger.Error("server failed", "error", err)
			return errors.Join(err, app.Close())
		}

		drainCtx, cancel := app.shutdownContext(ctx)
		defer cancel()

		return app.shutdownWithin(drainCtx)
	case <-ctx.Done():
		drainCtx, cancel := app.shutdownContext(ctx)
		defer cancel()

		return app.drainServe(drainCtx, served)
	}
}

// normalServeExit reports the one outcome that means the server stopped normally:
// Shutdown and Close make http.Server.Serve return ErrServerClosed, and Serve never
// returns nil.
func normalServeExit(err error) bool {
	return errors.Is(err, http.ErrServerClosed)
}

// shutdownContext gives a normal shutdown the configured deadline while keeping
// values from the caller's context.
func (app *App) shutdownContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), app.config.Server.ShutdownTimeout)
}

// shutdownWithin starts or joins the shared shutdown and returns when it
// completes or the deadline expires. A timed-out shutdown is forced closed so
// completion never waits on a server that holds the drain longer than allowed.
func (app *App) shutdownWithin(ctx context.Context) error {
	done := make(chan error, 1)
	go func() { done <- app.Shutdown(ctx) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		select {
		case err := <-done:
			return err
		default:
		}

		return errors.Join(ctx.Err(), app.Close())
	}
}

// drainServe performs shutdown and then waits for Serve to return under the same
// deadline. A completed drain whose Serve has not returned yet is still bounded.
func (app *App) drainServe(ctx context.Context, served <-chan error) error {
	shutdownErr := app.shutdownWithin(ctx)

	select {
	case err := <-served:
		if normalServeExit(err) {
			err = nil
		}

		return errors.Join(shutdownErr, err)
	case <-ctx.Done():
		select {
		case err := <-served:
			if normalServeExit(err) {
				err = nil
			}

			return errors.Join(shutdownErr, err)
		default:
		}

		return errors.Join(shutdownErr, ctx.Err(), app.Close())
	}
}

// Shutdown starts one shared drain. The first caller supplies its context;
// concurrent and later callers wait for and receive the same result. Service
// shutdown hooks run after the drain, in reverse registration order.
func (app *App) Shutdown(ctx context.Context) error {
	app.shutdownOnce.Do(func() {
		if err := app.server.Shutdown(ctx); err != nil {
			app.shutdownErr = errors.Join(err, app.Close())
			return
		}

		app.shutdownErr = app.runShutdownHooks(ctx)
	})

	return app.shutdownErr
}

// Close immediately stops the server, closing its listeners and connections, and
// tears the application services down. Hooks get their own deadline bounded by
// Config.ShutdownTimeout because Close carries no context.
func (app *App) Close() error {
	err := app.server.Close()

	hookCtx, cancel := context.WithTimeout(context.Background(), app.config.Server.ShutdownTimeout)
	defer cancel()

	return errors.Join(err, app.runShutdownHooks(hookCtx))
}
