package fast

import (
	"context"
	"errors"
	"net"

	"github.com/valyala/fasthttp"
)

// Serve runs the engine on listener.
func (e *Engine) Serve(listener net.Listener) error {
	tracked := &trackedListener{Listener: listener, engine: e}
	e.mu.Lock()
	e.listeners[tracked] = struct{}{}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.listeners, tracked)
		e.mu.Unlock()
	}()

	return e.server().Serve(tracked)
}

// Shutdown drains active requests.
func (e *Engine) Shutdown(ctx context.Context) error {
	return e.server().ShutdownWithContext(ctx)
}

// Close immediately closes every listener and connection accepted by Serve.
// It does not wait for active handlers. Connections a handler hijacked are
// owned by the handler and are removed from the engine's set.
func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()

	var err error
	for listener := range e.listeners {
		err = errors.Join(err, listener.closeLocked())
	}
	for conn := range e.conns {
		err = errors.Join(err, conn.Close())
		delete(e.conns, conn)
	}

	return err
}

// server returns the fasthttp server, creating it on first use.
func (e *Engine) server() *fasthttp.Server {
	if e.srv == nil {
		e.srv = &fasthttp.Server{
			Handler:   e.dispatch,
			ConnState: e.connState,
		}
		if e.maxBodyBytes > 0 {
			e.srv.MaxRequestBodySize = int(min(e.maxBodyBytes, int64(^uint(0)>>1)))
		}
	}

	return e.srv
}

// connState releases a connection once fasthttp closes or hijacks it.
func (e *Engine) connState(conn net.Conn, state fasthttp.ConnState) {
	if state != fasthttp.StateClosed && state != fasthttp.StateHijacked {
		return
	}

	e.mu.Lock()
	delete(e.conns, conn)
	e.mu.Unlock()
}

// trackedListener adds accepted connections to the engine's set. The engine
// mutex guards both the set and closed, so an accept racing Close either adds
// the connection before Close sees it or sees closed and closes it itself.
type trackedListener struct {
	net.Listener
	engine *Engine
	closed bool
}

func (l *trackedListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}

	e := l.engine
	e.mu.Lock()
	if l.closed {
		e.mu.Unlock()
		_ = conn.Close()
		return nil, net.ErrClosed
	}
	e.conns[conn] = struct{}{}
	e.mu.Unlock()

	return conn, nil
}

func (l *trackedListener) Close() error {
	l.engine.mu.Lock()
	defer l.engine.mu.Unlock()
	return l.closeLocked()
}

func (l *trackedListener) closeLocked() error {
	if l.closed {
		return nil
	}
	l.closed = true
	return l.Listener.Close()
}
