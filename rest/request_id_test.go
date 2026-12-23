package rest_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestRequestIDGeneratedAndPropagated(t *testing.T) {
	mux := newMux(rest.Options{Config: func(c *rest.Config) { c.RequestID = true }})
	mux.Get("/id", func(c *rest.Context) error {
		return c.JSON(map[string]string{
			"id":      c.Req.ID(),
			"context": rest.RequestID(c.Req.Context()),
		})
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/id", "", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	id := response.Header().Get(rest.RequestIDHeader)
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
		t.Fatalf("generated request ID = %q, want 32 lowercase hex characters", id)
	}

	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["id"] != id || body["context"] != id {
		t.Fatalf("body = %v, header = %q", body, id)
	}
}

func TestRequestIDPreservesReasonableIncomingHeader(t *testing.T) {
	var received string
	mux := newMux(rest.Options{Config: func(c *rest.Config) { c.RequestID = true }})
	mux.Get("/id", func(c *rest.Context) error {
		received = c.Req.ID()
		return c.Text(received)
	})

	ids := []string{
		"a",
		"edge-1.a:b_c",
		"ABCdef0123456789",
		strings.Repeat("x", 128),
	}
	for _, id := range ids {
		request := httptest.NewRequest(http.MethodGet, "/id", nil)
		request.Header.Set(rest.RequestIDHeader, id)
		response := pass(t, mux, request)

		if received != id || response.Body.String() != id || response.Header().Get(rest.RequestIDHeader) != id {
			t.Fatalf("request ID = %q, body = %q, header = %q; want %q", received, response.Body.String(), response.Header().Get(rest.RequestIDHeader), id)
		}
	}
}

func TestRequestIDReplacesUnreasonableIncomingHeader(t *testing.T) {
	var received string
	mux := newMux(rest.Options{Config: func(c *rest.Config) { c.RequestID = true }})
	mux.Get("/id", func(c *rest.Context) error {
		received = c.Req.ID()
		return c.Text(received)
	})

	for _, invalid := range []string{
		"",
		"contains space",
		"contains/slash",
		"contains\nnewline",
		"中文标识",
		strings.Repeat("x", 129),
	} {
		request := httptest.NewRequest(http.MethodGet, "/id", nil)
		request.Header.Set(rest.RequestIDHeader, invalid)
		response := pass(t, mux, request)

		id := response.Header().Get(rest.RequestIDHeader)
		if len(id) != 32 || received != id || id == invalid || response.Body.String() != id {
			t.Fatalf("invalid incoming %q produced id %q (body %q, handler %q)", invalid, id, response.Body.String(), received)
		}
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
			t.Fatalf("generated request ID = %q", id)
		}
	}
}

func TestRequestIDResponseHeaderOverrideAndEmptyFallback(t *testing.T) {
	mux := newMux(rest.Options{Config: func(c *rest.Config) { c.RequestID = true }})
	mux.Get("/custom", func(c *rest.Context) error {
		return c.Text(c.Req.ID()).Header(rest.RequestIDHeader, "gateway-assigned")
	})
	mux.Get("/empty", func(c *rest.Context) error {
		return c.Text(c.Req.ID()).Header(rest.RequestIDHeader, "")
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/custom", "", "")
	if got := response.Header().Get(rest.RequestIDHeader); got != "gateway-assigned" {
		t.Fatalf("custom response request ID = %q", got)
	}
	if response.Body.String() == "gateway-assigned" {
		t.Fatal("handler request ID changed with the response header override")
	}

	response = serve(serveStandard(t, mux), http.MethodGet, "/empty", "", "")
	id := response.Body.String()
	if id == "" || response.Header().Get(rest.RequestIDHeader) != id {
		t.Fatalf("empty header fallback: header = %q, body = %q", response.Header().Get(rest.RequestIDHeader), id)
	}
}

func TestRequestIDIsSetForEarlyCommitAndErrorResponses(t *testing.T) {
	quietLogs(t)
	mux := newMux(rest.Options{Config: func(c *rest.Config) { c.RequestID = true }})
	mux.Get("/stream", func(c *rest.Context) error {
		return c.StreamFunc(func(r *rest.Response) error {
			_, err := r.WriteString("hello")
			return err
		})
	})
	mux.Get("/panic", func(*rest.Context) error { panic("boom") })
	mux.Get("/only-get", func(c *rest.Context) error { return c.NoContent() })

	for _, test := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/stream", http.StatusOK},
		{http.MethodGet, "/missing", http.StatusNotFound},
		{http.MethodPost, "/only-get", http.StatusMethodNotAllowed},
		{http.MethodGet, "/panic", http.StatusInternalServerError},
	} {
		response := serve(mux, test.method, test.path, "", "")
		if response.Code != test.status {
			t.Fatalf("%s %s: status = %d, want %d", test.method, test.path, response.Code, test.status)
		}
		if id := response.Header().Get(rest.RequestIDHeader); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
			t.Fatalf("%s %s: request ID = %q", test.method, test.path, id)
		}
	}
}

func TestRequestIDSurvivesScopeContextReplacement(t *testing.T) {
	var fromContext string
	kernel := &rest.Kernel{
		Config: &rest.Config{RequestID: true},
		Scope: func(*rest.Request) context.Context {
			type scopeKey struct{}
			return context.WithValue(context.Background(), scopeKey{}, true)
		},
		Handler: func(c *rest.Context) error {
			fromContext = rest.RequestID(c.Req.Context())
			return c.Text(c.Req.ID())
		},
	}

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(rest.RequestIDHeader, "scope-req-1")
	response := httptest.NewRecorder()
	kernel.ServeHTTP(response, request)

	if fromContext != "scope-req-1" || response.Body.String() != "scope-req-1" ||
		response.Header().Get(rest.RequestIDHeader) != "scope-req-1" {
		t.Fatalf("context = %q, body = %q, header = %q", fromContext, response.Body.String(), response.Header().Get(rest.RequestIDHeader))
	}
}

func TestRequestIDIsEmptyOutsideRequestContext(t *testing.T) {
	if got := rest.RequestID(context.Background()); got != "" {
		t.Fatalf("RequestID(background) = %q", got)
	}
}

func TestRequestIDDisabled(t *testing.T) {
	kernel := rest.New(rest.Options{Routes: func(r *rest.Router) {
		r.Get("/", func(c *rest.Context) error {
			if c.Req.ID() != "" || rest.RequestID(c.Req.Context()) != "" {
				t.Fatal("unexpected ID")
			}
			return c.NoContent()
		})
	}})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(rest.RequestIDHeader, "external")
	w := httptest.NewRecorder()
	kernel.ServeHTTP(w, req)
	if w.Code != 204 || w.Header().Get(rest.RequestIDHeader) != "" {
		t.Fatal(w)
	}
}

func TestRequestIDSurvivesSetContextReplacement(t *testing.T) {
	mux := newMux(rest.Options{Config: func(c *rest.Config) { c.RequestID = true }})
	mux.Get("/", func(c *rest.Context) error {
		c.Req.SetContext(context.Background())

		return c.JSON(map[string]string{
			"id":      c.Req.ID(),
			"context": rest.RequestID(c.Req.Context()),
		})
	})

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(rest.RequestIDHeader, "set-context-1")
	response := pass(t, mux, request)

	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["id"] != "set-context-1" || body["context"] != "set-context-1" ||
		response.Header().Get(rest.RequestIDHeader) != "set-context-1" {
		t.Fatalf("body = %v, header = %q", body, response.Header().Get(rest.RequestIDHeader))
	}
}

func TestRequestIDSurvivesScopePanic(t *testing.T) {
	quietLogs(t)

	handlerRan := false
	kernel := &rest.Kernel{
		Config: &rest.Config{RequestID: true},
		Scope: func(*rest.Request) context.Context {
			panic("scope boom")
		},
		Handler: func(*rest.Context) error {
			handlerRan = true
			return nil
		},
	}

	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set(rest.RequestIDHeader, "scope-panic-1")
	response := httptest.NewRecorder()
	kernel.ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %q", response.Code, response.Body.String())
	}
	if got := response.Header().Get(rest.RequestIDHeader); got != "scope-panic-1" {
		t.Fatalf("request ID = %q, want scope-panic-1", got)
	}
	if handlerRan {
		t.Fatal("handler ran after a scope panic")
	}
}

func TestRequestIDConcurrentRequestsDoNotShareIDs(t *testing.T) {
	router := newMux(rest.Options{Config: func(c *rest.Config) { c.RequestID = true }})
	router.Get("/id/{n}", func(c *rest.Context) error {
		runtime.Gosched()

		want := "req-" + c.Req.Param("n")
		if id := c.Req.ID(); id != want {
			return fmt.Errorf("request ID = %q, want %q", id, want)
		}
		if id := rest.RequestID(c.Req.Context()); id != want {
			return fmt.Errorf("context request ID = %q, want %q", id, want)
		}

		return c.Text(want)
	})
	handler := serveStandard(t, router)

	const requests = 64
	var wg sync.WaitGroup
	failures := make(chan string, requests)
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()

			id := fmt.Sprintf("req-%d", i)
			request := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/id/%d", i), nil)
			request.Header.Set(rest.RequestIDHeader, id)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != http.StatusOK || response.Body.String() != id ||
				response.Header().Get(rest.RequestIDHeader) != id {
				failures <- fmt.Sprintf("want %s: status = %d, body = %q, header = %q",
					id, response.Code, response.Body.String(), response.Header().Get(rest.RequestIDHeader))
			}
		}()
	}
	wg.Wait()
	close(failures)

	for failure := range failures {
		t.Error(failure)
	}
}
