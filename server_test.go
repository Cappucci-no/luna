package luna

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
)

func TestServeDrainsOnShutdownAndReturnsNil(t *testing.T) {
	app := New(serveOptions(time.Second))
	app.Get("/", func(c *rest.Context) error { return c.Text("ok") })
	listener := listen(t)

	served := make(chan error, 1)
	go func() { served <- app.Serve(context.Background(), listener) }()
	waitReady(t, listener)

	require.NoError(t, app.Shutdown(context.Background()))

	select {
	case err := <-served:
		require.NoError(t, err)
	case <-time.After(time.Second):
		require.Fail(t, "Serve did not return after Shutdown")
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
		req, _ := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/block", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-entered

	started := time.Now()
	cancel()

	select {
	case err := <-served:
		require.Error(t, err)
		assert.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(time.Second):
		require.Fail(t, "Serve did not return after the shutdown timeout")
	}
	assert.LessOrEqual(t, time.Since(started), 300*time.Millisecond, "cancelled serve waited too long")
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

	require.NoError(t, app.Shutdown(context.Background()))
	require.NoError(t, <-served)
	assert.Same(t, previous, slog.Default(), "Serve changed the process logger")
}

func TestCloseStopsServer(t *testing.T) {
	app := New(serveOptions(time.Second))
	app.Get("/", func(c *rest.Context) error { return c.Text("ok") })
	listener := listen(t)

	served := make(chan error, 1)
	go func() { served <- app.Serve(context.Background(), listener) }()
	waitReady(t, listener)

	require.NoError(t, app.Close())

	select {
	case err := <-served:
		require.NoError(t, err)
	case <-time.After(time.Second):
		require.Fail(t, "Serve did not return after Close")
	}
}

func TestShutdownStopsWaitingAtContextDeadline(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	entered := make(chan struct{})
	app := New(serveOptions(time.Second))
	app.OnShutdown(func(context.Context) error {
		close(entered)
		<-release
		return nil
	})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })
	listener := listen(t)
	served := make(chan error, 1)
	go func() { served <- app.Serve(context.Background(), listener) }()
	waitReady(t, listener)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	result := make(chan error, 1)
	go func() { result <- app.Shutdown(ctx) }()

	select {
	case err := <-result:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(started), 500*time.Millisecond, "Shutdown waited for a hook that ignored its context")
	case <-time.After(time.Second):
		require.Fail(t, "Shutdown blocked on a hook that ignored its context")
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		require.Fail(t, "shutdown hook did not start")
	}
	select {
	case err := <-served:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(time.Second):
		require.Fail(t, "Serve did not return after Shutdown timed out")
	}
}

func TestCloseBoundsBlockingHook(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	entered := make(chan struct{})
	app := New(serveOptions(40 * time.Millisecond))
	app.OnShutdown(func(context.Context) error {
		close(entered)
		<-release
		return nil
	})

	started := time.Now()
	result := make(chan error, 1)
	go func() { result <- app.Close() }()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(started), 500*time.Millisecond, "Close waited for a hook that ignored its context")
	case <-time.After(time.Second):
		require.Fail(t, "Close blocked on a hook that ignored its context")
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		require.Fail(t, "shutdown hook did not start")
	}
}

func TestServeCancellationBoundsBlockingHook(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })

	entered := make(chan struct{})
	app := New(serveOptions(40 * time.Millisecond))
	app.OnShutdown(func(context.Context) error {
		close(entered)
		<-release
		return nil
	})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })
	listener := listen(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- app.Serve(ctx, listener) }()
	waitReady(t, listener)

	started := time.Now()
	cancel()
	select {
	case err := <-served:
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(started), 500*time.Millisecond, "cancelled Serve waited for a hook that ignored its context")
	case <-time.After(time.Second):
		require.Fail(t, "Serve blocked on a hook that ignored its context")
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		require.Fail(t, "shutdown hook did not start")
	}
}

func TestConcurrentShutdownRespectsCallerDeadline(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)

	entered := make(chan struct{})
	app := New(serveOptions(time.Second))
	app.OnShutdown(func(context.Context) error {
		close(entered)
		<-release
		return nil
	})

	first := make(chan error, 1)
	go func() { first <- app.Shutdown(context.Background()) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		require.Fail(t, "shutdown hook did not start")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { second <- app.Shutdown(ctx) }()
	select {
	case err := <-second:
		require.ErrorIs(t, err, context.DeadlineExceeded)
	case <-time.After(time.Second):
		require.Fail(t, "a second Shutdown caller waited for another caller's hook")
	}

	unblock()
	select {
	case err := <-first:
		require.NoError(t, err)
	case <-time.After(time.Second):
		require.Fail(t, "the first Shutdown caller did not finish after the hook returned")
	}
}

func TestRunRejectsNegativeServerTimeouts(t *testing.T) {
	app := New(Options{Configure: func(c *Config) { c.Server.ShutdownTimeout = -time.Second }})

	err := app.Run()
	require.Error(t, err, "negative timeout was accepted")
}

func TestLimitedCapsConcurrentConnections(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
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
		require.NoError(t, err)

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
			require.Fail(t, "two connections were not accepted")
		}
	}

	third := dial()
	defer third.Close()

	select {
	case conn := <-accepted:
		require.Failf(t, "third connection accepted while both slots were taken", "%v", conn.RemoteAddr())
	case <-time.After(100 * time.Millisecond):
	}

	served[0].Close()
	_ = second.Close()

	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(5 * time.Second):
		require.Fail(t, "a released slot did not admit the waiting connection")
	}
}

func TestLimitedLeavesListenerAlone(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })

	assert.Equal(t, raw, limited(raw, 0), "a zero cap must not wrap the listener")
}

func TestLimitedCloseUnblocksAcceptAtCapacity(t *testing.T) {
	raw, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	listener := limited(raw, 1)
	defer listener.Close()

	client, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	defer client.Close()

	conn, err := listener.Accept()
	require.NoError(t, err)
	defer conn.Close()

	done := make(chan error, 1)
	go func() {
		_, err := listener.Accept()
		done <- err
	}()

	require.NoError(t, listener.Close())

	select {
	case err := <-done:
		require.ErrorIs(t, err, net.ErrClosed)
	case <-time.After(time.Second):
		require.Fail(t, "Accept still waiting for a slot after Close")
	}
}

func TestServeClosesListenerOnStartupFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	app := New(serveOptions(-time.Second))
	err = app.Serve(context.Background(), listener)
	require.Error(t, err, "Serve accepted a negative shutdown timeout")
	require.ErrorIs(t, listener.Close(), net.ErrClosed, "listener remained open after startup failure")
}

func TestListenFailureReleasesServicesBuiltDuringStartup(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	occupied := listen(t)
	var hooks atomic.Int32
	app := New(Options{
		Logger: slog.New(slog.NewJSONHandler(nopWriter{}, nil)),
		Services: Services(func(runtime Runtime) (*appServices, error) {
			runtime.OnShutdown(func(context.Context) error {
				hooks.Add(1)
				return nil
			})

			return &appServices{Name: "startup"}, nil
		}),
	})
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	err := app.Run(occupied.Addr().String())
	require.Error(t, err, "Run succeeded on an occupied address")
	assert.Equal(t, int32(1), hooks.Load(), "cleanup hooks did not run once")
}

func TestRunAddressOverridesConfiguration(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	occupied := listen(t)
	occupiedAddr := occupied.Addr().(*net.TCPAddr)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	overrideAddr := probe.Addr().String()
	require.NoError(t, probe.Close())

	app := New(Options{
		Configure: func(c *Config) {
			c.Server.Host = "127.0.0.1"
			c.Server.Port = occupiedAddr.Port
			c.Server.ShutdownTimeout = time.Second
		},
		Logger: slog.New(slog.NewJSONHandler(nopWriter{}, nil)),
	})
	app.Get("/health", func(c *rest.Context) error { return c.Text("ok") })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- app.RunContext(ctx, overrideAddr) }()

	client := &http.Client{Timeout: 100 * time.Millisecond}
	deadline := time.Now().Add(3 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			require.Failf(t, "RunContext exited before serving", "%v", err)
		default:
		}

		resp, err := client.Get("http://" + overrideAddr + "/health")
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && string(body) == "ok" {
				ready = true
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !ready {
		cancel()
		require.Fail(t, "server did not become ready on the address override")
	}

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		require.Fail(t, "RunContext did not stop after cancellation")
	}
}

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
	require.NoError(t, err)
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

	require.Fail(t, "server did not start accepting")
}
