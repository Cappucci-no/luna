package rest_test

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestHandlerPanicReturns500AndLogsStack(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	mux := rest.New(rest.Options{})
	mux.Get("/", func(c *rest.Context) error {
		panic("boom")
	})

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}

	logged := logs.String()
	for _, want := range []string{`"handler panic"`, `"stack"`, "boom", "goroutine"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log missing %q: %s", want, logged)
		}
	}
}

func TestPanicAfterCommitKeepsCommittedResponse(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	mux := rest.New(rest.Options{})
	mux.Get("/", func(c *rest.Context) error {
		c.WriteHeader(http.StatusAccepted)
		panic("late boom")
	})

	engine := serveStandard(t, mux)
	recorder := httptest.NewRecorder()
	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("recovered: %v", recovered)
			}
		}()
		engine.ServeHTTP(recorder, httptest.NewRequest("GET", "/", nil))
	}()

	if recorder.Code != http.StatusAccepted || recorder.Body.String() != "" {
		t.Fatalf("response: %d %q", recorder.Code, recorder.Body.String())
	}

	if logged := logs.String(); !strings.Contains(logged, "late boom") || !strings.Contains(logged, `"stack"`) {
		t.Fatalf("log missing panic: %s", logged)
	}
}

func TestPanicAbortHandlerIsForwarded(t *testing.T) {
	stub := stubMux(t, func(c *rest.Context) error {
		panic(http.ErrAbortHandler)
	})

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler {
			t.Fatalf("recovered: %v", recovered)
		}
	}()

	stub.endpoint(&bareWriter{header: make(http.Header)}, bareReader{})
	t.Fatal("expected panic")
}

func TestMiddlewarePanicReturns500(t *testing.T) {
	mux := newMux(rest.Options{Middleware: func(chain *rest.Chain) {
		chain.Append(func(c *rest.Context, next rest.Handler) error {
			panic("middleware boom")
		})
	}})
	mux.Get("/", func(c *rest.Context) error { return c.Text("reachable") })

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestErrorHandlerPanicBecomes500(t *testing.T) {
	mux := newMux()
	mux.SetErrorHandler(func(c *rest.Context, err error) {
		panic("error handler boom")
	})
	mux.Get("/", func(c *rest.Context) error { return errors.New("business error") })

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestDeferredProducerPanicReturns500(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error {
		return c.StreamFunc(func(*rest.Response) error {
			panic("stream boom")
		})
	})

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestPanicLogsOneDiagnosticRecord(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	mux := rest.New(rest.Options{})
	mux.Get("/", func(c *rest.Context) error {
		panic("boom")
	})

	if response := serve(serveStandard(t, mux), "GET", "/", "", ""); response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", response.Code)
	}

	records := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1:\n%s", len(records), logs.String())
	}
	if !strings.Contains(records[0], `"handler panic"`) || !strings.Contains(records[0], `"stack"`) {
		t.Fatalf("record = %s", records[0])
	}
}

func TestBusinessServerErrorStillLogsFailure(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	mux := rest.New(rest.Options{})
	mux.Get("/", func(c *rest.Context) error {
		return errors.New("database unavailable")
	})

	if response := serve(serveStandard(t, mux), "GET", "/", "", ""); response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", response.Code)
	}

	logged := logs.String()
	if !strings.Contains(logged, `"request failed"`) || !strings.Contains(logged, "database unavailable") {
		t.Fatalf("log = %s", logged)
	}
}
