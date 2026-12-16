package luna

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

type lifecycleEngine struct {
	serve    func(net.Listener) error
	shutdown func(context.Context) error
	close    func() error
}

func (e *lifecycleEngine) Handle(engine.Pattern, engine.Endpoint) {}

func (e *lifecycleEngine) Serve(listener net.Listener) error {
	if e.serve != nil {
		return e.serve(listener)
	}

	return nil
}

func (e *lifecycleEngine) Shutdown(ctx context.Context) error {
	if e.shutdown != nil {
		return e.shutdown(ctx)
	}

	return nil
}

func (e *lifecycleEngine) Close() error {
	if e.close != nil {
		return e.close()
	}

	return nil
}

func shutdownOptions(target engine.Engine, timeout time.Duration) (engine.Factory, Options) {
	return func() (engine.Engine, error) { return target, nil }, Options{
		Config: func(c *Config) {
			c.Server.ShutdownTimeout = timeout
			c.HTTP.MaxBodyBytes = 0
		},
	}
}

func TestServeNormalNilDrainsWithoutClosing(t *testing.T) {
	var shutdownCalls, closeCalls atomic.Int32
	target := &lifecycleEngine{
		serve:    func(net.Listener) error { return nil },
		shutdown: func(context.Context) error { shutdownCalls.Add(1); return nil },
		close:    func() error { closeCalls.Add(1); return nil },
	}
	factory, options := shutdownOptions(target, time.Second)
	app := NewWithEngine(factory, options)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	if err := app.Serve(context.Background(), listener); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	if shutdownCalls.Load() != 1 || closeCalls.Load() != 0 {
		t.Fatalf("lifecycle: shutdown=%d close=%d", shutdownCalls.Load(), closeCalls.Load())
	}
}

func TestServeNormalExitHonorsShutdownTimeout(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	target := &lifecycleEngine{
		serve: func(net.Listener) error { return nil },
		shutdown: func(ctx context.Context) error {
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		close: func() error { unblock(); return nil },
	}
	factory, options := shutdownOptions(target, 30*time.Millisecond)
	app := NewWithEngine(factory, options)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	started := time.Now()
	err = app.Serve(context.Background(), listener)
	elapsed := time.Since(started)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Serve error: %v", err)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("normal exit waited %s", elapsed)
	}
}

func TestServeCancellationForcesBlockedClose(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	startedServe := make(chan struct{})
	var shutdownCalls, closeCalls atomic.Int32
	target := &lifecycleEngine{
		serve: func(net.Listener) error {
			close(startedServe)
			<-release
			return nil
		},
		shutdown: func(context.Context) error {
			shutdownCalls.Add(1)
			<-release
			return nil
		},
		close: func() error {
			closeCalls.Add(1)
			unblock()
			return nil
		},
	}
	factory, options := shutdownOptions(target, 30*time.Millisecond)
	app := NewWithEngine(factory, options)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- app.Serve(ctx, listener) }()
	<-startedServe
	cancel()

	startedAt := time.Now()
	select {
	case err := <-served:
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Serve error: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not return after shutdown timeout")
	}
	if elapsed := time.Since(startedAt); elapsed > 300*time.Millisecond {
		t.Fatalf("cancelled serve waited %s", elapsed)
	}
	if shutdownCalls.Load() != 1 || closeCalls.Load() == 0 {
		t.Fatalf("lifecycle: shutdown=%d close=%d", shutdownCalls.Load(), closeCalls.Load())
	}
}

func TestServeLeavesProcessLogger(t *testing.T) {
	previous := slog.Default()
	t.Cleanup(func() { slog.SetDefault(previous) })

	factory, options := shutdownOptions(&lifecycleEngine{}, DefaultConfig().Server.ShutdownTimeout)
	// One Config callback owns every setting, so composing options chains the
	// callbacks instead of layering two of them.
	configure := options.Config
	options.Config = func(c *Config) {
		configure(c)
		c.Log.Format = "json"
	}
	app := NewWithEngine(factory, options)
	app.Get("/", func(c *rest.Context) error { return c.NoContent() })

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer listener.Close()

	if err := app.Serve(context.Background(), listener); err != nil {
		t.Fatal(err)
	}
	if slog.Default() != previous {
		t.Fatal("Serve changed the process logger")
	}
}
