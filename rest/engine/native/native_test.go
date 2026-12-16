package native

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/engine/internal/enginetest"
)

// newMux builds a Mux with quiet process logging and optional extra options.
func newMux(t *testing.T, configure func(*rest.Options)) *rest.Mux {
	t.Helper()

	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	opts := rest.Options{}
	if configure != nil {
		configure(&opts)
	}

	return rest.New(opts)
}

// serve runs one request through the standard engine.
func serve(t *testing.T, mux *rest.Mux, method, target, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()

	engine, err := NewStandard()
	if err != nil {
		t.Fatal(err)
	}
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	response := httptest.NewRecorder()
	engine.ServeHTTP(response, request)

	return response
}

func TestFileServesFromConfiguredFS(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	mux := newMux(t, func(o *rest.Options) { o.Files = os.DirFS(dir) })
	mux.Get("/", func(c *rest.Context) error { return c.File("hello.txt") })

	response := serve(t, mux, "GET", "/", "", "")
	if response.Code != 200 || response.Body.String() != "hello" {
		t.Fatalf("file: %d %q", response.Code, response.Body.String())
	}

	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Range", "bytes=0-1")
	recorder := httptest.NewRecorder()

	engine, err := NewStandard()
	if err != nil {
		t.Fatal(err)
	}
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}
	engine.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusPartialContent || recorder.Body.String() != "he" {
		t.Fatalf("range: %d %q", recorder.Code, recorder.Body.String())
	}
}

func TestFileRejectsCommittedReply(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	var fileErr error
	mux := newMux(t, func(o *rest.Options) { o.Files = os.DirFS(dir) })
	mux.Get("/", func(c *rest.Context) error {
		c.WriteHeader(http.StatusAccepted)
		fileErr = c.File("hello.txt")

		return nil
	})

	response := serve(t, mux, "GET", "/", "", "")
	if !errors.Is(fileErr, rest.ErrResponseCommitted) || response.Code != http.StatusAccepted {
		t.Fatalf("committed: %v %d", fileErr, response.Code)
	}
}

func TestWrapHandlerTracksReply(t *testing.T) {
	mux := newMux(t, nil)
	mux.Get("/", rest.WrapHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Standard", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, "standard")
	})))

	response := serve(t, mux, "GET", "/", "", "")
	if response.Code != http.StatusCreated || response.Body.String() != "standard" {
		t.Fatalf("wrap: %d %q", response.Code, response.Body.String())
	}

	if response.Header().Get("X-Standard") != "yes" {
		t.Fatalf("header: %v", response.Header())
	}
}

func TestFlushReachesWriter(t *testing.T) {
	mux := newMux(t, nil)
	mux.Get("/", func(c *rest.Context) error { return c.Flush() })

	engine, err := NewStandard()
	if err != nil {
		t.Fatal(err)
	}
	if err := mux.Handle(engine); err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest("GET", "/", nil))
	if !recorder.Flushed {
		t.Fatal("flush did not reach the writer")
	}
}

func TestParseFormFeedsBinding(t *testing.T) {
	mux := newMux(t, nil)
	mux.Post("/", func(c *rest.Context) error {
		var input struct {
			Name string `form:"name"`
		}
		if err := c.Req.BindFormInto(&input); err != nil {
			return err
		}

		return c.Text(input.Name)
	})

	response := serve(t, mux, "POST", "/", "application/x-www-form-urlencoded", "name=Luna")
	if response.Code != 200 || response.Body.String() != "Luna" {
		t.Fatalf("form: %d %q", response.Code, response.Body.String())
	}
}

func TestNewStandardAppliesConfig(t *testing.T) {
	engine, err := NewStandard(func(c *Config) {
		c.ReadTimeout = 3 * time.Second
		c.ReadHeaderTimeout = 2 * time.Second
		c.WriteTimeout = time.Minute
		c.IdleTimeout = 4 * time.Second
		c.MaxHeaderBytes = 4096
	})
	if err != nil {
		t.Fatal(err)
	}

	server := engine.server
	if server.ReadTimeout != 3*time.Second ||
		server.ReadHeaderTimeout != 2*time.Second ||
		server.WriteTimeout != time.Minute ||
		server.IdleTimeout != 4*time.Second ||
		server.MaxHeaderBytes != 4096 {
		t.Fatalf("server config was not applied: %+v", server)
	}
}

func TestNewStandardRejectsNegativeConfig(t *testing.T) {
	for name, configure := range map[string]func(*Config){
		"ReadTimeout":       func(c *Config) { c.ReadTimeout = -1 },
		"ReadHeaderTimeout": func(c *Config) { c.ReadHeaderTimeout = -1 },
		"WriteTimeout":      func(c *Config) { c.WriteTimeout = -1 },
		"IdleTimeout":       func(c *Config) { c.IdleTimeout = -1 },
		"MaxHeaderBytes":    func(c *Config) { c.MaxHeaderBytes = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewStandard(configure); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestContract(t *testing.T) {
	enginetest.Run(t, New)
}

// TestMuxHTTPHandlerServesRoutes proves the standard engine can hand its route
// set to a caller that owns the net/http server instead of Engine.Serve.
func TestMuxHTTPHandlerServesRoutes(t *testing.T) {
	mux := rest.New(rest.Options{Engine: New})
	mux.Get("/greet/{name}", func(c *rest.Context) error {
		return c.Text("hello " + c.Req.Param("name"))
	})

	handler, err := mux.HTTPHandler()
	if err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(handler)
	defer server.Close()

	response, err := http.Get(server.URL + "/greet/luna")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "hello luna" {
		t.Fatalf("greet: %d %q", response.StatusCode, body)
	}
}
