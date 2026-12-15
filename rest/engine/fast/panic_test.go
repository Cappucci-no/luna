package fast

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"testing"
	"time"

	restengine "github.com/Cappucci-no/luna/rest/engine"
)

func startFastServer(t *testing.T, engine *Engine) (string, string) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	served := make(chan error, 1)
	go func() { served <- engine.Serve(listener) }()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		if err := engine.Shutdown(ctx); err != nil {
			_ = engine.Close()
		}
		select {
		case <-served:
		case <-time.After(2 * time.Second):
			_ = engine.Close()
		}
	})

	return "http://" + listener.Addr().String(), listener.Addr().String()
}

func TestPanicBeforeWriteReturns500AndServerStaysAlive(t *testing.T) {
	previous := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(previous)

	engine := mustNewEngine(t)
	engine.Handle(restengine.Pattern{Method: http.MethodGet, Path: "/panic"}, func(restengine.ResponseWriter, restengine.RequestReader) {
		panic("boom")
	})
	engine.Handle(restengine.Pattern{Method: http.MethodGet, Path: "/ok"}, func(w restengine.ResponseWriter, _ restengine.RequestReader) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	base, _ := startFastServer(t, engine)

	response, err := http.Get(base + "/panic")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusInternalServerError || string(body) != "Internal Server Error\n" {
		t.Fatalf("panic reply: status=%d body=%q", response.StatusCode, body)
	}

	response, err = http.Get(base + "/ok")
	if err != nil {
		t.Fatalf("server stopped after panic: %v", err)
	}
	body, _ = io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("follow-up reply: status=%d body=%q", response.StatusCode, body)
	}
}

func TestPanicAfterWriteAbortsConnectionAndServerStaysAlive(t *testing.T) {
	previous := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(previous)

	engine := mustNewEngine(t)
	engine.Handle(restengine.Pattern{Method: http.MethodGet, Path: "/partial"}, func(w restengine.ResponseWriter, _ restengine.RequestReader) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		panic("boom")
	})
	engine.Handle(restengine.Pattern{Method: http.MethodGet, Path: "/ok"}, func(w restengine.ResponseWriter, _ restengine.RequestReader) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	base, address := startFastServer(t, engine)

	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(conn, "GET /partial HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(conn)
	_ = conn.Close()
	if len(data) != 0 {
		t.Fatalf("partial response was sent: %q", data)
	}

	response, err := http.Get(base + "/ok")
	if err != nil {
		t.Fatalf("server stopped after aborted request: %v", err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("follow-up reply: status=%d body=%q", response.StatusCode, body)
	}
}
