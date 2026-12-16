package luna

import (
	"net"
	"testing"
	"time"
)

// TestLimitedCapsConcurrentConnections proves the cap holds at accept: the third
// connection waits until a served one closes, and its slot is released exactly once.
func TestLimitedCapsConcurrentConnections(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	listener := limited(raw, 2)
	t.Cleanup(func() { _ = listener.Close() })

	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			accepted <- conn
		}
	}()

	dial := func() net.Conn {
		t.Helper()

		conn, err := net.Dial("tcp", raw.Addr().String())
		if err != nil {
			t.Fatal(err)
		}

		return conn
	}

	first, second := dial(), dial()
	defer first.Close()

	served := make([]net.Conn, 0, 2)
	for range 2 {
		select {
		case conn := <-accepted:
			served = append(served, conn)
		case <-time.After(5 * time.Second):
			t.Fatal("two connections were not accepted")
		}
	}

	third := dial()
	defer third.Close()

	select {
	case conn := <-accepted:
		t.Fatalf("third connection accepted while both slots were taken: %v", conn.RemoteAddr())
	case <-time.After(100 * time.Millisecond):
	}

	served[0].Close()
	_ = second.Close()

	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("a released slot did not admit the waiting connection")
	}
}

// TestLimitedLeavesListenerAlone proves a disabled cap returns the caller's
// listener, so the operating system keeps deciding how many connections to accept.
func TestLimitedLeavesListenerAlone(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	if limited(raw, 0) != raw {
		t.Fatal("a zero cap must not wrap the listener")
	}
}
