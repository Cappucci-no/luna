package fast

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest/engine"
)

func TestCloseStopsActiveConnectionImmediately(t *testing.T) {
	fastEngine := mustNewEngine(t)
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

func TestShutdownWaitsForActiveHandler(t *testing.T) {
	fastEngine := mustNewEngine(t)
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseHandler()

	fastEngine.Handle(engine.Pattern{Method: "GET", Path: "/"}, func(w engine.ResponseWriter, _ engine.RequestReader) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- fastEngine.Serve(listener) }()

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	responses := make(chan *http.Response, 1)
	responseErrors := make(chan error, 1)
	go func() {
		response, err := client.Get("http://" + listener.Addr().String() + "/")
		if err != nil {
			responseErrors <- err
			return
		}
		responses <- response
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- fastEngine.Shutdown(ctx) }()

	select {
	case err := <-done:
		t.Fatalf("Shutdown returned before the handler finished: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	releaseHandler()

	select {
	case err := <-responseErrors:
		t.Fatal(err)
	case response := <-responses:
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err != nil || string(body) != "ok" {
			t.Fatalf("response: %q, %v", body, err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("client did not receive the drained response")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown did not return after draining")
	}

	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after Shutdown")
	}
}

func TestServeAfterShutdownIsRejected(t *testing.T) {
	fastEngine := mustNewEngine(t)
	if err := fastEngine.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	if err := fastEngine.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve after Shutdown: %v", err)
	}
	if conn, err := listener.Accept(); err == nil {
		_ = conn.Close()
		t.Fatal("listener is still open after rejected Serve")
	}
}
