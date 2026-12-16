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

// serveOptions returns options that set only the shutdown timeout, so a test
// handler never depends on request policy.
func serveOptions(timeout time.Duration) Options {
	return Options{
		Configure: func(c *Config) {
			c.Server.ShutdownTimeout = timeout
		},
	}
}

// listen opens a loopback listener and closes it after the test.
func listen(t *testing.T) net.Listener {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	return listener
}

// waitReady blocks until the server accepts a connection on listener.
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

	// One Config callback owns every setting, so composing options chains the
	// callbacks instead of layering two of them.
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

func TestNewRejectsNegativeServerTimeouts(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("negative timeout was accepted")
		}
	}()

	New(Options{Configure: func(c *Config) { c.Server.BodyTimeout = -time.Second }})
}
