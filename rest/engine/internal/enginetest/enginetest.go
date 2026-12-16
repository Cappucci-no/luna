// Package enginetest holds the engine contract tests shared by the built-in
// engines. It talks to engines only through the REST surface, so the root module
// stays independent of any concrete engine.
package enginetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine"
)

// New builds an engine for one contract run.
// New is the engine factory a contract test supplies, the same shape an
// application passes to rest.Options.Engine or luna.NewWithEngine.
type New = engine.Factory

// Run executes the engine contract against newEngine. Each subtest owns its
// server and listener, so failures do not leak between capabilities.
func Run(t *testing.T, newEngine New) {
	// The framework logs through slog.Default, so silence it for the suite.
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	t.Run("Response", func(t *testing.T) { testResponse(t, newEngine) })
	t.Run("Request", func(t *testing.T) { testRequest(t, newEngine) })
	t.Run("Recovery", func(t *testing.T) { testRecovery(t, newEngine) })
	t.Run("StandardHandler", func(t *testing.T) { testStandardHandler(t, newEngine) })
	t.Run("BodyLimit", func(t *testing.T) { testBodyLimit(t, newEngine) })
	t.Run("MultipartCleanup", func(t *testing.T) { testMultipartCleanup(t, newEngine) })
	t.Run("File", func(t *testing.T) { testFile(t, newEngine) })
}

// startServer builds a Mux and an engine, then serves it on a loopback listener.
func startServer(t *testing.T, newEngine New, options rest.Options, configure func(*rest.Mux)) string {
	t.Helper()

	options.Engine = newEngine
	mux := rest.New(options)
	if configure != nil {
		configure(mux)
	}

	serving, err := mux.Engine()
	if err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	served := make(chan error, 1)
	go func() { served <- serving.Serve(listener) }()

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		if err := serving.Shutdown(ctx); err != nil {
			_ = serving.Close()
		}
		select {
		case err := <-served:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(3 * time.Second):
			_ = serving.Close()
			t.Errorf("Serve did not return after Shutdown")
		}
	})

	return "http://" + listener.Addr().String()
}

func testResponse(t *testing.T, newEngine New) {
	var produced atomic.Bool
	writeErrors := make(chan error, 1)

	base := startServer(t, newEngine, rest.Options{}, func(mux *rest.Mux) {
		mux.Get("/replace", func(c *rest.Context) error {
			if err := c.Redirect("/old"); err != nil {
				return err
			}

			return c.JSON("ok")
		})
		mux.Get("/head", func(c *rest.Context) error { return c.Text("hello") })
		mux.Get("/replaced", func(c *rest.Context) error {
			if err := c.NoContent(); err != nil {
				return err
			}

			return c.JSON(map[string]string{"message": "ok"})
		})
		mux.Get("/stream", func(c *rest.Context) error {
			return c.StreamFunc(func(r *rest.Response) error {
				produced.Store(true)
				_, err := r.Write([]byte("stream"))
				return err
			})
		})
		mux.Get("/no-content", func(c *rest.Context) error {
			if err := c.NoContent(); err != nil {
				return err
			}
			_, err := c.Write([]byte("ignored"))
			writeErrors <- err

			return nil
		})
	})

	response := do(t, base, http.MethodGet, "/replace", "", nil)
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, `"ok"`)
	if response.Header.Get("Location") != "" {
		t.Fatalf("stale Location: %q", response.Header.Get("Location"))
	}
	if got := response.Header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type: %q", got)
	}

	response = do(t, base, http.MethodGet, "/replaced", "", nil)
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, `{"message":"ok"}`)

	response = do(t, base, http.MethodHead, "/head", "", nil)
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, "")
	if response.ContentLength != 5 {
		t.Fatalf("HEAD Content-Length: %d", response.ContentLength)
	}

	produced.Store(false)
	response = do(t, base, http.MethodHead, "/stream", "", nil)
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, "")
	if produced.Load() {
		t.Fatal("HEAD ran the stream producer")
	}

	response = do(t, base, http.MethodGet, "/stream", "", nil)
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, "stream")

	response = do(t, base, http.MethodGet, "/head", "", nil)
	assertStatus(t, response, http.StatusOK)
	bodyBytes, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if string(bodyBytes) != "hello" || response.ContentLength != int64(len(bodyBytes)) {
		t.Fatalf("GET Content-Length: body=%q length=%d", bodyBytes, response.ContentLength)
	}

	response = do(t, base, http.MethodGet, "/no-content", "", nil)
	assertStatus(t, response, http.StatusNoContent)
	assertBody(t, response, "")
	if err := <-writeErrors; !errors.Is(err, http.ErrBodyNotAllowed) {
		t.Fatalf("204 write error: %v", err)
	}
}

func testRequest(t *testing.T, newEngine New) {
	type payload struct {
		Name string `json:"name"`
	}

	base := startServer(t, newEngine, rest.Options{}, func(mux *rest.Mux) {
		mux.Post("/items/{id}", func(c *rest.Context) error {
			input, err := c.Req.BindJSON[payload]()
			if err != nil {
				return err
			}

			return c.Text(c.Req.Param("id") + "|" + input.Name + "|" +
				c.Req.Query("q") + "|" + c.Req.Header("X-Test"))
		})
	})

	body := `{"name":"luna"}`
	request, err := http.NewRequest(http.MethodPost, base+"/items/a%2Fb?q=1", bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Test", "yes")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, "a/b|luna|1|yes")
}

func testRecovery(t *testing.T, newEngine New) {
	base := startServer(t, newEngine, rest.Options{}, func(mux *rest.Mux) {
		mux.Get("/panic", func(*rest.Context) error { panic("boom") })
		mux.Get("/abort", func(*rest.Context) error { panic(http.ErrAbortHandler) })
		mux.Get("/abort-after-write", func(c *rest.Context) error {
			c.WriteHeader(http.StatusOK)
			if _, err := c.Response.Write([]byte("partial")); err != nil {
				return err
			}
			panic("boom")
		})
	})

	response := do(t, base, http.MethodGet, "/panic", "", nil)
	assertStatus(t, response, http.StatusInternalServerError)
	assertBody(t, response, `{"message":"Internal Server Error"}`)

	for _, path := range []string{"/abort", "/abort-after-write"} {
		response, err := http.Get(base + path)
		if err == nil {
			_, readErr := io.ReadAll(response.Body)
			_ = response.Body.Close()
			if readErr == nil {
				t.Fatalf("%s: connection was not aborted", path)
			}
		}
	}
}

func testStandardHandler(t *testing.T, newEngine New) {
	base := startServer(t, newEngine, rest.Options{}, func(mux *rest.Mux) {
		mux.Get("/wrap", rest.WrapHandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Wrapped", "yes")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, "wrapped")
		}))
	})

	response := do(t, base, http.MethodGet, "/wrap", "", nil)
	assertStatus(t, response, http.StatusCreated)
	assertBody(t, response, "wrapped")
	if got := response.Header.Get("X-Wrapped"); got != "yes" {
		t.Fatalf("X-Wrapped: %q", got)
	}
}

func testBodyLimit(t *testing.T, newEngine New) {
	type payload struct {
		Name string `json:"name"`
	}

	options := rest.Options{Config: func(c *rest.Config) { c.MaxBodyBytes = 4 }}
	base := startServer(t, newEngine, options, func(mux *rest.Mux) {
		mux.Post("/", func(c *rest.Context) error {
			_, err := c.Req.BindJSON[payload]()
			return err
		})
	})

	response := do(t, base, http.MethodPost, "/", "application/json", bytes.NewBufferString(`{"name":"luna"}`))
	assertStatus(t, response, http.StatusRequestEntityTooLarge)
}

func testMultipartCleanup(t *testing.T, newEngine New) {
	tempDir := t.TempDir()
	t.Setenv("TMPDIR", tempDir)

	const fileSize = 64 << 10
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "upload.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte("x"), fileSize)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	options := rest.Options{Config: func(c *rest.Config) {
		c.MultipartMemory = 1024
		c.MaxBodyBytes = 1 << 20
	}}
	base := startServer(t, newEngine, options, func(mux *rest.Mux) {
		mux.Post("/upload", func(c *rest.Context) error {
			file, header, err := c.Req.FormFile("file")
			if err != nil {
				return err
			}
			defer file.Close()

			data, err := io.ReadAll(file)
			if err != nil {
				return err
			}

			return c.Text(strconv.Itoa(len(data)) + "|" + header.Filename)
		})
	})

	response := do(t, base, http.MethodPost, "/upload", writer.FormDataContentType(), bytes.NewReader(body.Bytes()))
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, strconv.Itoa(fileSize)+"|upload.bin")

	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("multipart temporary files remain: %v", entries)
	}
}

func testFile(t *testing.T, newEngine New) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	options := rest.Options{Files: os.DirFS(dir)}
	base := startServer(t, newEngine, options, func(mux *rest.Mux) {
		mux.Get("/file", func(c *rest.Context) error { return c.File("hello.txt") })
	})

	response := do(t, base, http.MethodGet, "/file", "", nil)
	assertStatus(t, response, http.StatusOK)
	assertBody(t, response, "hello")

	request, err := http.NewRequest(http.MethodGet, base+"/file", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", "bytes=0-1")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	assertStatus(t, response, http.StatusPartialContent)
	assertBody(t, response, "he")
}

func do(t *testing.T, base, method, path, contentType string, body io.Reader) *http.Response {
	t.Helper()

	request, err := http.NewRequest(method, base+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = response.Body.Close() })

	return response
}

func assertStatus(t *testing.T, response *http.Response, want int) {
	t.Helper()

	if response.StatusCode != want {
		t.Fatalf("status: got %d want %d", response.StatusCode, want)
	}
}

func assertBody(t *testing.T, response *http.Response, want string) {
	t.Helper()

	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if got := string(data); got != want {
		t.Fatalf("body: got %q want %q", got, want)
	}
}
