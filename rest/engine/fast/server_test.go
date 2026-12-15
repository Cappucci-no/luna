package fast

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest/engine"
)

func TestCloseStopsActiveConnectionImmediately(t *testing.T) {
	fastEngine := NewEngine()
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	fastEngine.Handle(engine.Pattern{Method: "GET", Path: "/"}, func(engine.ResponseWriter, engine.RequestReader) {
		close(started)
		<-release
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	served := make(chan error, 1)
	go func() { served <- fastEngine.Serve(listener) }()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if _, err := conn.Write([]byte("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}

	closed := make(chan error, 1)
	go func() { closed <- fastEngine.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close is waiting for the active handler")
	}

	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var buf [1]byte
	_, err = conn.Read(buf[:])
	if err == nil {
		t.Fatal("connection is still open after Close")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("connection is still open after Close")
	}

	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after Close")
	}
}
