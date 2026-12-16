package luna

import (
	"net"
	"sync"
)

// capListener bounds how many connections are served at once. Accept blocks while
// the cap is reached, so the kernel backlog absorbs a burst instead of the process
// opening unbounded sockets. A connection frees its slot when it closes.
type capListener struct {
	net.Listener
	slots chan struct{}
}

// capConn releases the listener slot when the connection closes.
type capConn struct {
	net.Conn
	once    sync.Once
	release func()
}

// limited wraps listener with the connection cap. A non-positive cap leaves the
// listener unchanged, so the operating system keeps deciding.
func limited(listener net.Listener, max int) net.Listener {
	if max <= 0 {
		return listener
	}

	return &capListener{Listener: listener, slots: make(chan struct{}, max)}
}

// Accept takes a slot before waiting for a connection and gives it back when the
// accept fails, so a closed listener never leaks capacity.
func (l *capListener) Accept() (net.Conn, error) {
	l.slots <- struct{}{}

	conn, err := l.Listener.Accept()
	if err != nil {
		<-l.slots

		return nil, err
	}

	return &capConn{Conn: conn, release: func() { <-l.slots }}, nil
}

// Close frees the slot once, even when a connection is closed twice.
func (c *capConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)

	return err
}
