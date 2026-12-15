package fast

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/valyala/fasthttp"
)

// trackedListener is the listener fasthttp actually serves. Accept registers each
// accepted connection under the engine lock, and ready closes when Accept is
// first entered or when Serve exits, which is the handshake Shutdown waits for.
type trackedListener struct {
	net.Listener

	engine *Engine
	ready  chan struct{}
	once   sync.Once
	closed bool
}

// started closes ready once.
func (l *trackedListener) started() {
	l.once.Do(func() { close(l.ready) })
}

// Accept marks the listener started, accepts one connection and registers it
// unless the engine is stopping or the listener closed.
func (l *trackedListener) Accept() (net.Conn, error) {
	l.started()

	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}

	e := l.engine
	e.mu.Lock()
	if l.closed || e.stopping {
		e.mu.Unlock()
		_ = conn.Close()

		return nil, net.ErrClosed
	}
	e.conns[conn] = struct{}{}
	e.mu.Unlock()

	return conn, nil
}

// Close closes the underlying listener once. Subsequent closes are no-ops so a
// graceful shutdown does not report a close error after Serve has already closed
// the listener.
func (l *trackedListener) Close() error {
	e := l.engine
	e.mu.Lock()
	if l.closed {
		e.mu.Unlock()
		return nil
	}
	l.closed = true
	e.mu.Unlock()

	return l.Listener.Close()
}

// Serve registers listener under the engine lock and serves it. A Serve after
// shutdown starts closes the supplied listener and reports http.ErrServerClosed.
func (e *Engine) Serve(listener net.Listener) error {
	l := &trackedListener{
		Listener: listener,
		engine:   e,
		ready:    make(chan struct{}),
	}

	e.mu.Lock()
	if e.stopping {
		e.mu.Unlock()
		_ = listener.Close()

		return http.ErrServerClosed
	}
	e.listeners[l] = struct{}{}
	e.mu.Unlock()

	defer func() {
		l.started()
		_ = l.Close()

		e.mu.Lock()
		delete(e.listeners, l)
		e.mu.Unlock()
	}()

	return e.srv.Serve(l)
}

// Shutdown marks the engine stopping, waits for each registered listener to
// start accepting (or for Serve to exit), hands the drain to fasthttp, and then
// confirms the engine's own connection set drained. All waiting is bounded by
// ctx. Concurrent Shutdown calls are serialized before the shutdown gate.
func (e *Engine) Shutdown(ctx context.Context) error {
	select {
	case e.shutdown <- struct{}{}:
		defer func() { <-e.shutdown }()
	case <-ctx.Done():
		return ctx.Err()
	}

	e.mu.Lock()
	e.stopping = true
	listeners := make([]*trackedListener, 0, len(e.listeners))
	for listener := range e.listeners {
		listeners = append(listeners, listener)
	}
	e.mu.Unlock()

	for _, listener := range listeners {
		select {
		case <-listener.ready:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	if err := e.srv.ShutdownWithContext(ctx); err != nil {
		return err
	}

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		e.mu.Lock()
		open := len(e.conns)
		e.mu.Unlock()
		if open == 0 {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// Close marks the engine stopping and closes every listener and tracked
// connection immediately. It does not wait for handlers or for startup.
func (e *Engine) Close() error {
	e.mu.Lock()
	e.stopping = true
	listeners := make([]*trackedListener, 0, len(e.listeners))
	for listener := range e.listeners {
		listeners = append(listeners, listener)
	}
	conns := make([]net.Conn, 0, len(e.conns))
	for conn := range e.conns {
		conns = append(conns, conn)
	}
	e.mu.Unlock()

	for _, listener := range listeners {
		_ = listener.Close()
	}
	for _, conn := range conns {
		_ = conn.Close()
	}

	return nil
}

// connState removes a connection from the engine set once it reaches a terminal
// state. A hijacked connection belongs to the hijacker and is no longer ours.
func (e *Engine) connState(conn net.Conn, state fasthttp.ConnState) {
	switch state {
	case fasthttp.StateClosed, fasthttp.StateHijacked:
		e.mu.Lock()
		delete(e.conns, conn)
		e.mu.Unlock()
	}
}

var _ net.Listener = (*trackedListener)(nil)
