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
		return errors.Join(err, app.cleanup())
	}

	return app.serve(ctx, listener)
}

// Serve owns listener, including when startup fails, and drains on cancellation.
//
//	err := app.Serve(ctx, listener)
func (app *App) Serve(ctx context.Context, listener net.Listener) error {
	if err := app.prepare(); err != nil {
		return errors.Join(err, listener.Close())
	}

	return app.serve(ctx, listener)
}

func (app *App) serve(ctx context.Context, listener net.Listener) error {
	served := make(chan error, 1)
	go func() {
		err := app.server.Serve(limited(listener, app.config.Server.MaxConnections))
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}

		served <- err
	}()

	select {
	case err := <-served:
		if err != nil {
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
		return errors.Join(shutdownErr, err)
	case <-ctx.Done():
		select {
		case err := <-served:
			return errors.Join(shutdownErr, err)
		default:
			return errors.Join(shutdownErr, ctx.Err(), app.Close())
		}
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
	return errors.Join(app.server.Close(), app.cleanup())
}

type capListener struct {
	net.Listener
	slots  chan struct{}
	closed chan struct{}
	once   sync.Once
}

type capConn struct {
	net.Conn
	once  sync.Once
	slots chan struct{}
}

func limited(listener net.Listener, max int) net.Listener {
	if max <= 0 {
		return listener
	}

	return &capListener{
		Listener: listener,
		slots:    make(chan struct{}, max),
		closed:   make(chan struct{}),
	}
}

func (l *capListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.closed:
		return nil, net.ErrClosed
	}

	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.slots

		return nil, err
	}

	return &capConn{Conn: conn, slots: l.slots}, nil
}

// Close also wakes Accept calls waiting for a free connection slot.
func (l *capListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

func (c *capConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { <-c.slots })

	return err
}
