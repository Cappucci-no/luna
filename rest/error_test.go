package rest_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestHandlerPanicReturns500AndLogsStack(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	mux := newMux(rest.Options{})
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
	mux := newMux(rest.Options{})
	mux.Get("/", func(c *rest.Context) error {
		c.WriteHeader(http.StatusAccepted)
		panic("late boom")
	})

	handler := serveStandard(t, mux)
	recorder := httptest.NewRecorder()
	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("recovered: %v", recovered)
			}
		}()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/", nil))
	}()

	if recorder.Code != http.StatusAccepted || recorder.Body.String() != "" {
		t.Fatalf("response: %d %q", recorder.Code, recorder.Body.String())
	}

	if logged := logs.String(); !strings.Contains(logged, "late boom") || !strings.Contains(logged, `"stack"`) {
		t.Fatalf("log missing panic: %s", logged)
	}
}

func TestPanicAbortHandlerIsForwarded(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(c *rest.Context) error { panic(http.ErrAbortHandler) })
	handler := serveStandard(t, mux)

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler {
			t.Fatalf("recovered: %v", recovered)
		}
	}()

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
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
	var logs bytes.Buffer
	captureLogs(t, &logs)
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Default(func(c *rest.Context, err error) error {
			panic("error handler boom")
		})
	}})
	mux.Get("/", func(c *rest.Context) error { return errors.New("business error") })

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}

	logged := logs.String()
	for _, want := range []string{`"error handler failed"`, "business error", "error handler boom", `"stack"`} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log missing %q: %s", want, logged)
		}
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
	mux := newMux(rest.Options{})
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
	mux := newMux(rest.Options{})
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

func TestErrorsMapWrappedDomainErrors(t *testing.T) {
	errNotFound := errors.New("domain: user not found")
	errDuplicate := errors.New("domain: user already exists")
	mux := newMux(rest.Options{Errors: func(errors *rest.Errors) {
		errors.Map(errNotFound, http.StatusNotFound).
			Map(errDuplicate, http.StatusConflict)
	}})
	mux.Get("/missing", func(c *rest.Context) error {
		return fmt.Errorf("load user: %w", errNotFound)
	})
	mux.Get("/duplicate", func(c *rest.Context) error {
		return fmt.Errorf("create user: %w", errDuplicate)
	})
	mux.Get("/unknown", func(c *rest.Context) error {
		return errors.New("database unavailable")
	})
	handler := serveStandard(t, mux)

	for _, test := range []struct {
		path   string
		status int
		body   string
	}{
		{"/missing", http.StatusNotFound, `{"message":"Not Found"}`},
		{"/duplicate", http.StatusConflict, `{"message":"Conflict"}`},
		{"/unknown", http.StatusInternalServerError, `{"message":"Internal Server Error"}`},
	} {
		response := serve(handler, http.MethodGet, test.path, "", "")
		if response.Code != test.status || response.Body.String() != test.body {
			t.Fatalf("%s: %d %s", test.path, response.Code, response.Body.String())
		}
		if got := response.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("%s: Content-Type = %q", test.path, got)
		}
	}
}

func TestErrorsRenderWinsByRegistrationOrder(t *testing.T) {
	errDomain := errors.New("domain failure")
	var rendered error
	mux := newMux(rest.Options{Errors: func(errors *rest.Errors) {
		errors.Render(errDomain, func(c *rest.Context, err error) error {
			rendered = err

			return c.Status(http.StatusTeapot).JSON(map[string]string{"message": "custom"})
		}).Map(errDomain, http.StatusBadRequest)
	}})
	mux.Get("/", func(c *rest.Context) error {
		return fmt.Errorf("use case: %w", errDomain)
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/", "", "")
	if response.Code != http.StatusTeapot || response.Body.String() != `{"message":"custom"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
	if !errors.Is(rendered, errDomain) || rendered == errDomain {
		t.Fatalf("renderer received %v, want the wrapped original error", rendered)
	}
}

func TestErrorsCopiesMappingsAtConstruction(t *testing.T) {
	errFirst := errors.New("first")
	errSecond := errors.New("second")
	var captured *rest.Errors
	mux := newMux(rest.Options{Errors: func(errors *rest.Errors) {
		captured = errors
		errors.Map(errFirst, http.StatusNotFound)
	}})
	captured.Map(errSecond, http.StatusConflict).Map(errFirst, http.StatusGone)
	mux.Get("/first", func(c *rest.Context) error { return errFirst })
	mux.Get("/second", func(c *rest.Context) error { return errSecond })
	handler := serveStandard(t, mux)

	if response := serve(handler, http.MethodGet, "/first", "", ""); response.Code != http.StatusNotFound {
		t.Fatalf("first: %d %s", response.Code, response.Body.String())
	}
	if response := serve(handler, http.MethodGet, "/second", "", ""); response.Code != http.StatusInternalServerError {
		t.Fatalf("second: %d %s", response.Code, response.Body.String())
	}
}

func TestErrorsDefaultHandlesUnmatchedErrors(t *testing.T) {
	mapped := errors.New("mapped failure")
	var handled error
	mux := newMux(rest.Options{Errors: func(errors *rest.Errors) {
		errors.Map(mapped, http.StatusConflict)
		errors.Default(func(c *rest.Context, err error) error {
			handled = err

			return c.Status(http.StatusBadGateway).JSON(map[string]string{"message": "unmatched"})
		})
	}})
	mux.Get("/mapped", func(c *rest.Context) error { return mapped })
	mux.Get("/unmatched", func(c *rest.Context) error { return errors.New("other failure") })
	handler := serveStandard(t, mux)

	if response := serve(handler, http.MethodGet, "/mapped", "", ""); response.Code != http.StatusConflict {
		t.Fatalf("mapped: %d %s", response.Code, response.Body.String())
	}
	response := serve(handler, http.MethodGet, "/unmatched", "", "")
	if response.Code != http.StatusBadGateway || response.Body.String() != `{"message":"unmatched"}` {
		t.Fatalf("unmatched: %d %s", response.Code, response.Body.String())
	}
	if handled == nil || handled.Error() != "other failure" {
		t.Fatalf("default handler received %v", handled)
	}
}

func TestErrorsDefaultCopiedAtConstruction(t *testing.T) {
	var captured *rest.Errors
	mux := newMux(rest.Options{Errors: func(errors *rest.Errors) {
		captured = errors
	}})
	captured.Default(func(c *rest.Context, err error) error {
		return c.Status(http.StatusTeapot).Text("installed after construction")
	})
	mux.Get("/", func(c *rest.Context) error { return errors.New("failure") })

	response := serve(serveStandard(t, mux), http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("late default reached the Mux: %d %s", response.Code, response.Body.String())
	}
}

func TestErrorsRejectsInvalidMappings(t *testing.T) {
	target := errors.New("domain failure")
	render := func(c *rest.Context, err error) error { return nil }
	for _, test := range []struct {
		name string
		call func(*rest.Errors)
	}{
		{"nil map target", func(e *rest.Errors) { e.Map(nil, http.StatusBadRequest) }},
		{"nil render target", func(e *rest.Errors) { e.Render(nil, render) }},
		{"nil renderer", func(e *rest.Errors) { e.Render(target, nil) }},
		{"nil default handler", func(e *rest.Errors) { e.Default(nil) }},
		{"success status", func(e *rest.Errors) { e.Map(target, http.StatusOK) }},
		{"below error range", func(e *rest.Errors) { e.Map(target, 399) }},
		{"above error range", func(e *rest.Errors) { e.Map(target, 600) }},
		{"non-standard status", func(e *rest.Errors) { e.Map(target, 499) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("expected configuration panic")
				}
			}()

			test.call(new(rest.Errors))
		})
	}
}

func TestErrorReplyMarshalFailureFallsBackOnce(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	businessErr := errors.New("business failure")
	var handled int
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Default(func(c *rest.Context, err error) error {
			handled++

			return c.Status(http.StatusConflict).JSON(make(chan int))
		})
	}})
	mux.Get("/", func(c *rest.Context) error { return businessErr })

	response := serve(serveStandard(t, mux), http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
	if handled != 1 {
		t.Fatalf("error handler calls = %d, want 1", handled)
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	logged := logs.String()
	for _, want := range []string{`"error handler failed"`, "business failure", "unsupported type: chan int"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log missing %q: %s", want, logged)
		}
	}
}

func TestErrorHandlerWithoutReplyFallsBackOnce(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	var handled int
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Default(func(c *rest.Context, err error) error {
			handled++

			return nil
		})
	}})
	mux.Get("/", func(c *rest.Context) error { return errors.New("business failure") })

	response := serve(serveStandard(t, mux), http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
	if handled != 1 {
		t.Fatalf("error handler calls = %d, want 1", handled)
	}
	if logged := logs.String(); !strings.Contains(logged, `"error handler failed"`) || !strings.Contains(logged, "business failure") || !strings.Contains(logged, "declared no reply") {
		t.Fatalf("log = %s", logged)
	}
}

func TestFallbackBypassesResponseCallbacksAndStaleHeaders(t *testing.T) {
	var calls int
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Default(func(c *rest.Context, err error) error {
			c.OnResponse(func(*rest.Response) { calls++ })
			c.Header("Content-Type", "text/plain")
			c.Header("Content-Length", "not-a-number")

			return errors.New("renderer failed")
		})
	}})
	mux.Get("/", func(c *rest.Context) error {
		c.OnResponse(func(*rest.Response) { calls++ })

		return errors.New("business failure")
	})

	response := serve(serveStandard(t, mux), http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
	if calls != 0 {
		t.Fatalf("response callbacks called %d times", calls)
	}
	if got := response.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := response.Header().Get("Content-Length"); got != "" {
		t.Fatalf("Content-Length = %q", got)
	}
}

func TestErrorHandlerFailureAfterCommitAborts(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	businessErr := errors.New("business failure")
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Default(func(c *rest.Context, err error) error {
			if _, writeErr := c.Response.Write([]byte("partial")); writeErr != nil {
				return writeErr
			}

			return errors.New("renderer failed after commit")
		})
	}})
	mux.Get("/", func(c *rest.Context) error { return businessErr })
	handler := serveStandard(t, mux)
	recorder := httptest.NewRecorder()

	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("recovered: %v", recovered)
			}
		}()
		handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/", nil))
	}()

	if recorder.Code != http.StatusOK || recorder.Body.String() != "partial" {
		t.Fatalf("response: %d %q", recorder.Code, recorder.Body.String())
	}
	logged := logs.String()
	for _, want := range []string{`"error handler failed"`, "business failure", "renderer failed after commit"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log missing %q: %s", want, logged)
		}
	}
}

func TestErrorsReportServerErrorOnceAndSkipMappedClientError(t *testing.T) {
	t.Run("server error", func(t *testing.T) {
		businessErr := errors.New("database unavailable")
		reporter := new(reportRecorder)
		mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
			e.Report = reporter.report
		}})
		mux.Get("/", func(c *rest.Context) error { return businessErr })

		response := serve(serveStandard(t, mux), "GET", "/", "", "")
		if response.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusInternalServerError)
		}
		reported := reporter.list()
		if len(reported) != 1 || !errors.Is(reported[0], businessErr) {
			t.Fatalf("reported = %v, want [%v]", reported, businessErr)
		}
	})

	t.Run("mapped client error", func(t *testing.T) {
		businessErr := errors.New("user not found")
		reporter := new(reportRecorder)
		mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
			e.Map(businessErr, http.StatusNotFound)
			e.Report = reporter.report
		}})
		mux.Get("/", func(c *rest.Context) error { return businessErr })

		response := serve(serveStandard(t, mux), "GET", "/", "", "")
		if response.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
		}
		if reported := reporter.list(); len(reported) != 0 {
			t.Fatalf("reported = %v, want none", reported)
		}
	})
}

func TestErrorHandlerFailureReportsOriginalAndSecondaryErrors(t *testing.T) {
	tests := []struct {
		name      string
		render    rest.ErrorHandler
		secondary string
	}{
		{
			name: "returned error",
			render: func(*rest.Context, error) error {
				return errors.New("renderer returned an error")
			},
			secondary: "renderer returned an error",
		},
		{
			name: "panic",
			render: func(*rest.Context, error) error {
				panic("renderer panicked")
			},
			secondary: "renderer panicked",
		},
		{
			name: "no reply",
			render: func(*rest.Context, error) error {
				return nil
			},
			secondary: "declared no reply",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			businessErr := errors.New("business failure")
			reporter := new(reportRecorder)
			mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
				e.Default(test.render)
				e.Report = reporter.report
			}})
			mux.Get("/", func(c *rest.Context) error { return businessErr })

			response := serve(serveStandard(t, mux), "GET", "/", "", "")
			if response.Code != http.StatusInternalServerError ||
				response.Body.String() != `{"message":"Internal Server Error"}` {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}

			reported := reporter.list()
			if len(reported) != 2 {
				t.Fatalf("reported = %v, want original and secondary errors", reported)
			}
			if !errors.Is(reported[0], businessErr) {
				t.Fatalf("first reported error = %v, want %v", reported[0], businessErr)
			}
			if !strings.Contains(reported[1].Error(), test.secondary) {
				t.Fatalf("second reported error = %v, want it to contain %q", reported[1], test.secondary)
			}
		})
	}
}

func TestErrorResponseWriteFailureReportsWriteErrorSeparately(t *testing.T) {
	businessErr := errors.New("business failure")
	writeErr := errors.New("response finalizer failed")
	reporter := new(reportRecorder)
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Report = reporter.report
		e.Default(func(c *rest.Context, _ error) error {
			c.OnResponse(func(*rest.Response) { panic(writeErr) })
			return c.Status(http.StatusInternalServerError).JSON(map[string]string{"message": "failure"})
		})
	}})
	mux.Get("/", func(c *rest.Context) error { return businessErr })

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError ||
		response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}

	reported := reporter.list()
	if len(reported) != 2 {
		t.Fatalf("reported = %v, want original and write errors once each", reported)
	}
	if !errors.Is(reported[0], businessErr) {
		t.Fatalf("first reported error = %v, want %v", reported[0], businessErr)
	}
	if !strings.Contains(reported[1].Error(), writeErr.Error()) {
		t.Fatalf("second reported error = %v, want it to contain %q", reported[1], writeErr)
	}
}

func TestErrorReplyWriteFailureAfterCommitReportsBothAndAborts(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	businessErr := errors.New("business failure")
	writerErr := errors.New("connection reset while writing")
	reporter := new(reportRecorder)
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Report = reporter.report
		e.Default(func(c *rest.Context, err error) error {
			return c.Status(http.StatusConflict).JSON(map[string]string{"message": "conflict"})
		})
	}})
	mux.Get("/", func(c *rest.Context) error { return businessErr })
	handler := serveStandard(t, mux)
	writer := &failingWriter{header: make(http.Header), err: writerErr}

	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("recovered: %v", recovered)
			}
		}()
		handler.ServeHTTP(writer, httptest.NewRequest("GET", "/", nil))
	}()

	if writer.status != http.StatusConflict {
		t.Fatalf("status = %d, want %d", writer.status, http.StatusConflict)
	}
	logged := logs.String()
	for _, want := range []string{`"error response failed"`, `"write_error"`, "business failure", writerErr.Error()} {
		if !strings.Contains(logged, want) {
			t.Fatalf("log missing %q: %s", want, logged)
		}
	}
	reported := reporter.list()
	if len(reported) != 2 || !errors.Is(reported[0], businessErr) || !errors.Is(reported[1], writerErr) {
		t.Fatalf("reported = %v, want [%v %v]", reported, businessErr, writerErr)
	}
}

func TestFallbackWriteFailureReportsFallbackWriteError(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	businessErr := errors.New("business failure")
	renderErr := errors.New("renderer failed")
	writerErr := errors.New("connection reset while writing fallback")
	reporter := new(reportRecorder)
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Report = reporter.report
		e.Default(func(*rest.Context, error) error { return renderErr })
	}})
	mux.Get("/", func(c *rest.Context) error { return businessErr })
	handler := serveStandard(t, mux)
	writer := &failingWriter{header: make(http.Header), err: writerErr}

	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("recovered: %v", recovered)
			}
		}()
		handler.ServeHTTP(writer, httptest.NewRequest("GET", "/", nil))
	}()

	if writer.status != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", writer.status, http.StatusInternalServerError)
	}
	reported := reporter.list()
	if len(reported) != 3 ||
		!errors.Is(reported[0], businessErr) ||
		!errors.Is(reported[1], renderErr) ||
		!errors.Is(reported[2], writerErr) {
		t.Fatalf("reported = %v, want [%v %v %v]", reported, businessErr, renderErr, writerErr)
	}
	if logged := logs.String(); !strings.Contains(logged, "fallback response write failed") {
		t.Fatalf("log missing fallback failure: %s", logged)
	}
}

func TestErrorsIgnoreIsEvaluatedPerErrorAtFailureBoundary(t *testing.T) {
	businessErr := errors.New("business failure")
	renderErr := errors.New("renderer failed")
	reporter := new(reportRecorder)
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Default(func(*rest.Context, error) error { return renderErr })
		e.Ignore = func(err error) bool { return errors.Is(err, businessErr) }
		e.Report = reporter.report
	}})
	mux.Get("/", func(c *rest.Context) error { return businessErr })

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
	reported := reporter.list()
	if len(reported) != 1 || !errors.Is(reported[0], renderErr) {
		t.Fatalf("reported = %v, want only [%v]", reported, renderErr)
	}
}

func TestErrorsReportHookPanicIsContained(t *testing.T) {
	var logs bytes.Buffer
	captureLogs(t, &logs)
	businessErr := errors.New("business failure")
	var calls int
	mux := newMux(rest.Options{Errors: func(e *rest.Errors) {
		e.Report = func(context.Context, error) {
			calls++
			panic("report hook failed")
		}
	}})
	mux.Get("/", func(c *rest.Context) error { return businessErr })

	response := serve(serveStandard(t, mux), "GET", "/", "", "")
	if response.Code != http.StatusInternalServerError ||
		response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if calls != 1 {
		t.Fatalf("report calls = %d, want 1", calls)
	}
	if logged := logs.String(); !strings.Contains(logged, `"error report failed"`) ||
		!strings.Contains(logged, "report hook failed") {
		t.Fatalf("log missing report hook failure: %s", logged)
	}
}

type reportRecorder struct {
	mu     sync.Mutex
	errors []error
}

func (r *reportRecorder) report(_ context.Context, err error) {
	r.mu.Lock()
	r.errors = append(r.errors, err)
	r.mu.Unlock()
}

func (r *reportRecorder) list() []error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]error(nil), r.errors...)
}

type failingWriter struct {
	header http.Header
	status int
	err    error
}

func (w *failingWriter) Header() http.Header { return w.header }

func (w *failingWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *failingWriter) Write([]byte) (int, error) { return 0, w.err }
