package luna

import (
	"context"
	"errors"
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

// Run serves until SIGINT or SIGTERM.
// A single addr overrides the configured server address.
//
//	err := app.Run()
func (app *App) Run(addr ...string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return app.RunContext(ctx, addr...)
}

// RunContext serves until ctx is cancelled.
// A single addr overrides the configured server address.
// It returns an error if given more than one address.
//
//	err := app.RunContext(ctx)
func (app *App) RunContext(ctx context.Context, addr ...string) error {
	if len(addr) > 1 {
		return errors.New("luna: RunContext accepts at most one address")
	}
	if err := app.prepare(); err != nil {
		return err
	}

	listenAddr := app.config.Server.addr()
	if len(addr) == 1 && addr[0] != "" {
		listenAddr = addr[0]
	}

	listener, err := net.Listen("tcp", listenAddr)
	if err != nil {
		app.logger.Error("listen failed", "addr", listenAddr, "error", err)
		return errors.Join(err, app.cleanup())
	}

	return app.serve(ctx, listener)
}

// Serve starts the HTTP server on listener and blocks until ctx is cancelled,
// draining active requests.
// It closes listener if startup fails.
//
//	err := app.Serve(ctx, listener)
func (app *App) Serve(ctx context.Context, listener net.Listener) error {
	if err := app.prepare(); err != nil {
		return errors.Join(err, listener.Close())
	}

	return app.serve(ctx, listener)
}

// Shutdown gracefully drains the server and runs shutdown hooks once.
//
//	err := app.Shutdown(ctx)
func (app *App) Shutdown(ctx context.Context) error {
	app.shutdownMu.Lock()
	if app.shutdownStarted {
		done := app.shutdownDone
		app.shutdownMu.Unlock()

		select {
		case <-done:
			return app.shutdownErr
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	app.shutdownStarted = true
	done := make(chan struct{})
	app.shutdownDone = done
	app.shutdownMu.Unlock()

	app.shutdownErr = app.shutdown(ctx)
	close(done)

	return app.shutdownErr
}

func (app *App) shutdown(ctx context.Context) error {
	if err := app.server.Shutdown(ctx); err != nil {
		return errors.Join(err, app.server.Close(), app.runShutdownHooks(ctx))
	}

	return app.runShutdownHooks(ctx)
}

// Close stops the server immediately and runs shutdown hooks once.
//
//	err := app.Close()
func (app *App) Close() error {
	return errors.Join(app.server.Close(), app.cleanup())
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
			app.logger.Error("server failed", "error", err)
			return errors.Join(err, app.Close())
		}

		drainCtx, cancel := app.shutdownContext(ctx)
		defer cancel()

		return app.Shutdown(drainCtx)
	case <-ctx.Done():
		drainCtx, cancel := app.shutdownContext(ctx)
		defer cancel()

		return app.drainServe(drainCtx, served)
	}
}

func (app *App) shutdownContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), app.config.Server.ShutdownTimeout)
}

func (app *App) drainServe(ctx context.Context, served <-chan error) error {
	shutdownErr := app.Shutdown(ctx)

	select {
	case err := <-served:
		return errors.Join(shutdownErr, err)
	case <-ctx.Done():
		select {
		case err := <-served:
			return errors.Join(shutdownErr, err)
		default:
			return errors.Join(shutdownErr, ctx.Err(), app.server.Close())
		}
	}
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

// Close closes the underlying listener and wakes Accept calls waiting for a slot.
func (l *capListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

func (c *capConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { <-c.slots })

	return err
}
