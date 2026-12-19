package luna

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
)

func serveOptions(timeout time.Duration) Options {
	return Options{
		Configure: func(c *Config) {
			c.Server.ShutdownTimeout = timeout
		},
	}
}

func listen(t *testing.T) net.Listener {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	return listener
}

func waitReady(t *testing.T, listener net.Listener) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", listener.Addr().String(), 50*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(time.Millisecond)
	}

	t.Fatal("server did not start accepting")
}

func TestServeDrainsOnShutdownAndReturnsNil(t *testing.T) {
	app := New(serveOptions(time.Second))
	app.Get("/", func(c *rest.Context) error { return c.Text("ok") })
	listener := listen(t)

	served := make(chan error, 1)
	go func() { served <- app.Serve(context.Background(), listener) }()
	waitReady(t, listener)

	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}

	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve after Shutdown: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after Shutdown")
	}
}

func TestServeCancellationForcesCloseAfterTimeout(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	entered := make(chan struct{})
	app := New(serveOptions(30 * time.Millisecond))
	app.Get("/block", func(c *rest.Context) error {
		once.Do(func() { close(entered) })
		<-release
		return c.NoContent()
	})
	listener := listen(t)

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- app.Serve(ctx, listener) }()
	waitReady(t, listener)

	go func() {
		request, _ := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/block", nil)
		if response, err := http.DefaultClient.Do(request); err == nil {
			_ = response.Body.Close()
		}
	}()
	<-entered

	started := time.Now()
	cancel()

	select {
	case err := <-served:
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Serve error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after the shutdown timeout")
	}
	if elapsed := time.Since(started); elapsed > 300*time.Millisecond {
		t.Fatalf("cancelled serve waited %s", elapsed)
	}
}

func TestServeLeavesProcessLogger(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	options := serveOptions(DefaultConfig().Server.ShutdownTimeout)
	configure := options.Configure
	options.Configure = func(c *Config) {
		configure(c)
		c.Log.Format = "json"
	}

	app := New(options)
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })
	listener := listen(t)

	served := make(chan error, 1)
	go func() { served <- app.Serve(context.Background(), listener) }()
	waitReady(t, listener)

	if err := app.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if slog.Default() != previous {
		t.Fatal("Serve changed the process logger")
	}
}

func TestCloseStopsServer(t *testing.T) {
	app := New(serveOptions(time.Second))
	app.Get("/", func(c *rest.Context) error { return c.Text("ok") })
	listener := listen(t)

	served := make(chan error, 1)
	go func() { served <- app.Serve(context.Background(), listener) }()
	waitReady(t, listener)

	if err := app.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("Serve after Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after Close")
	}
}

func TestRunRejectsNegativeServerTimeouts(t *testing.T) {
	app := New(Options{Configure: func(c *Config) { c.REST.BodyTimeout = -time.Second }})

	if err := app.Run(); err == nil {
		t.Fatal("negative timeout was accepted")
	}
}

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

func TestLimitedCloseUnblocksAcceptAtCapacity(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	listener := limited(raw, 1)
	defer listener.Close()

	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	done := make(chan error, 1)
	go func() {
		_, err := listener.Accept()
		done <- err
	}()

	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept returned %v, want net.ErrClosed", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Accept still waiting for a slot after Close")
	}
}

func TestServeClosesListenerOnStartupFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	app := New(serveOptions(-time.Second))
	if err := app.Serve(context.Background(), listener); err == nil {
		t.Fatal("Serve accepted a negative shutdown timeout")
	}
	if err := listener.Close(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("listener remained open after startup failure: %v", err)
	}
}
