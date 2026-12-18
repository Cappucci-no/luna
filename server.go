package luna

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 2 * time.Minute
	maxHeaderBytes    = 1 << 20
)

func (app *App) Run(addr ...string) error {
	if len(addr) > 1 {
		return errors.New("luna: Run accepts at most one address")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return app.RunContext(ctx, addr...)
}

func (app *App) RunContext(ctx context.Context, addr ...string) error {
	if len(addr) > 1 {
		return errors.New("luna: RunContext accepts at most one address")
	}
	if err := app.prepare(); err != nil {
		return err
	}

	slog.SetDefault(app.kernel.Logger)

	listenAddr := app.config.Server.addr()
	if len(addr) == 1 && addr[0] != "" {
		listenAddr = addr[0]
	}

	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		app.kernel.Logger.Error("listen failed", "addr", listenAddr, "error", err)
		cleanupCtx, cancel := app.shutdownContext(context.Background())
		cleanupErr := app.runShutdownHooks(cleanupCtx)
		cancel()

		return errors.Join(err, cleanupErr)
	}

	return app.serve(ctx, listener)
}

func (app *App) Serve(ctx context.Context, listener net.Listener) error {
	if err := app.prepare(); err != nil {
		return err
	}

	return app.serve(ctx, listener)
}

func (app *App) serve(ctx context.Context, listener net.Listener) error {
	served := make(chan error, 1)
	go func() { served <- app.server.Serve(limited(listener, app.config.Server.MaxConnections)) }()

	select {
	case err := <-served:
		if !normalServeExit(err) {
			app.kernel.Logger.Error("server failed", "error", err)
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

func normalServeExit(err error) bool {
	return errors.Is(err, http.ErrServerClosed)
}

func (app *App) shutdownContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), app.config.Server.ShutdownTimeout)
}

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

func (app *App) Close() error {
	err := app.server.Close()

	hookCtx, cancel := context.WithTimeout(context.Background(), app.config.Server.ShutdownTimeout)
	defer cancel()

	return errors.Join(err, app.runShutdownHooks(hookCtx))
}

type capListener struct {
	net.Listener
	slots chan struct{}
}

type capConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func limited(listener net.Listener, max int) net.Listener {
	if max <= 0 {
		return listener
	}

	return &capListener{Listener: listener, slots: make(chan struct{}, max)}
}

func (l *capListener) Accept() (net.Conn, error) {
	l.slots <- struct{}{}

	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.slots

		return nil, err
	}

	return &capConn{Conn: conn, release: func() { <-l.slots }}, nil
}

func (c *capConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)

	return err
}
