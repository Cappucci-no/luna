package rest_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
	"github.com/Cappucci-no/luna/validation"
)

var (
	errTestMissing  = errors.New("test missing")
	errTestConflict = errors.New("test conflict")
	errTestUpstream = errors.New("test upstream")
)

type errorStatusCode struct {
	code int
}

func (e errorStatusCode) Error() string {
	return "status error"
}

func (e errorStatusCode) StatusCode() int {
	return e.code
}

type errorTimeout struct {
	timeout bool
}

func (e errorTimeout) Error() string {
	return "network failure"
}

func (e errorTimeout) Timeout() bool {
	return e.timeout
}

func (e errorTimeout) Temporary() bool {
	return false
}

func TestErrorValue(t *testing.T) {
	tests := []struct {
		name        string
		err         rest.Error
		wantMessage string
		wantStatus  int
		wantCause   error
	}{
		{
			name:        "not found",
			err:         rest.Error{Status: http.StatusNotFound},
			wantMessage: "Not Found",
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "conflict with cause",
			err:         rest.Error{Status: http.StatusConflict, Err: errTestConflict},
			wantMessage: "Conflict",
			wantStatus:  http.StatusConflict,
			wantCause:   errTestConflict,
		},
		{
			name:        "wrapped cause",
			err:         rest.Error{Status: http.StatusBadGateway, Err: fmt.Errorf("upstream: %w", errTestUpstream)},
			wantMessage: "Bad Gateway",
			wantStatus:  http.StatusBadGateway,
			wantCause:   errTestUpstream,
		},
		{
			name:        "unknown status",
			err:         rest.Error{},
			wantMessage: "",
			wantStatus:  0,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.wantMessage, test.err.Error())
			assert.Equal(t, test.wantStatus, test.err.StatusCode())
			if test.wantCause == nil {
				assert.NoError(t, test.err.Unwrap())
				return
			}
			assert.ErrorIs(t, test.err, test.wantCause)
			assert.NotContains(t, test.err.Error(), test.wantCause.Error())
		})
	}
}

func TestErrorsMapValidStatuses(t *testing.T) {
	tests := []struct {
		name   string
		status int
	}{
		{"bad request lower boundary", http.StatusBadRequest},
		{"teapot", http.StatusTeapot},
		{"unavailable for legal reasons", http.StatusUnavailableForLegalReasons},
		{"internal server error", http.StatusInternalServerError},
		{"network authentication required upper boundary", http.StatusNetworkAuthenticationRequired},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Errors: func(e *rest.Errors) {
				assert.Same(t, e, e.Map(errTestMissing, test.status))
			}})
			engine.Get("/", func(*rest.Context) error {
				return fmt.Errorf("wrapped: %w", errTestMissing)
			})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.status, resp.Code)
			assert.JSONEq(t, fmt.Sprintf(`{"message":%q}`, http.StatusText(test.status)), resp.Body.String())
			assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
		})
	}
}

func TestErrorsMapPanics(t *testing.T) {
	const invalidStatus = "rest: error mapping requires a standard 4xx or 5xx status"
	tests := []struct {
		name      string
		target    error
		status    int
		wantPanic string
	}{
		{"nil target", nil, http.StatusNotFound, "rest: error mapping target is nil"},
		{"success status", errTestMissing, http.StatusOK, invalidStatus},
		{"status below range", errTestMissing, http.StatusBadRequest - 1, invalidStatus},
		{"non-standard client status", errTestMissing, 499, invalidStatus},
		{"non-standard server status", errTestMissing, 599, invalidStatus},
		{"status above range", errTestMissing, 600, invalidStatus},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, test.wantPanic, func() {
				new(rest.Errors).Map(test.target, test.status)
			})
		})
	}
}

func TestErrorsMiddleware(t *testing.T) {
	type errorMapping struct {
		target error
		status int
	}
	tests := []struct {
		name       string
		mappings   []errorMapping
		err        error
		wantStatus int
		wantBody   string
	}{
		{
			name: "maps first registered match",
			mappings: []errorMapping{
				{errTestMissing, http.StatusNotFound},
				{errTestConflict, http.StatusConflict},
			},
			err:        errors.Join(errTestMissing, errTestConflict),
			wantStatus: http.StatusNotFound,
			wantBody:   `{"message":"Not Found"}`,
		},
		{
			name: "registration order wins for joined error",
			mappings: []errorMapping{
				{errTestConflict, http.StatusConflict},
				{errTestMissing, http.StatusNotFound},
			},
			err:        errors.Join(errTestMissing, errTestConflict),
			wantStatus: http.StatusConflict,
			wantBody:   `{"message":"Conflict"}`,
		},
		{
			name: "matches later rule",
			mappings: []errorMapping{
				{errTestMissing, http.StatusNotFound},
				{errTestConflict, http.StatusConflict},
			},
			err:        errors.Join(errTestUpstream, errTestConflict),
			wantStatus: http.StatusConflict,
			wantBody:   `{"message":"Conflict"}`,
		},
		{
			name:       "matches wrapped error",
			mappings:   []errorMapping{{errTestMissing, http.StatusNotFound}},
			err:        fmt.Errorf("lookup: %w", errTestMissing),
			wantStatus: http.StatusNotFound,
			wantBody:   `{"message":"Not Found"}`,
		},
		{
			name:       "unmatched error defaults to 500",
			mappings:   []errorMapping{{errTestMissing, http.StatusNotFound}},
			err:        errTestUpstream,
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"message":"Internal Server Error"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				observedErr    error
				observedStatus int
				innerErr       error
				innerStatus    int
			)
			engine := newEngine(testOptions{
				Middleware: func(chain *[]rest.Middleware) {
					*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
						observedErr = next(c)
						observedStatus = c.Resp.StatusCode()

						return observedErr
					})
				},
				Errors: func(e *rest.Errors) {
					for _, mapping := range test.mappings {
						e.Map(mapping.target, mapping.status)
					}
				},
			})
			engine.Get("/", func(*rest.Context) error { return test.err }).Middleware(
				func(c *rest.Context, next rest.Handler) error {
					innerErr = next(c)
					innerStatus = c.Resp.StatusCode()

					return innerErr
				},
			)

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.JSONEq(t, test.wantBody, resp.Body.String())
			assert.NoError(t, observedErr)
			assert.Equal(t, test.wantStatus, observedStatus)
			assert.Equal(t, test.err, innerErr)
			assert.Equal(t, http.StatusOK, innerStatus)
		})
	}
}

func TestErrorsMiddlewareSkipsSuccessfulResponse(t *testing.T) {
	renders := 0
	engine := newEngine(testOptions{Errors: func(e *rest.Errors) {
		e.Handler(func(*rest.Context, error) error {
			renders++
			return nil
		})
	}})
	engine.Get("/", func(c *rest.Context) error { return c.Text("ok") })

	resp := serve(engine, http.MethodGet, "/", "", "")
	assert.Equal(t, http.StatusOK, resp.Code)
	assert.Equal(t, "ok", resp.Body.String())
	assert.Zero(t, renders)
}

func TestErrorsMiddlewareRejectsCommittedResponse(t *testing.T) {
	renders := 0
	engine := newEngine(testOptions{Errors: func(e *rest.Errors) {
		e.Handler(func(*rest.Context, error) error {
			renders++
			return nil
		})
	}})
	engine.Get("/", func(c *rest.Context) error {
		c.WriteHeader(http.StatusNoContent)

		return errTestMissing
	})

	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		serve(engine, http.MethodGet, "/", "", "")
	})
	assert.Zero(t, renders)
}

func TestErrorsHandler(t *testing.T) {
	tests := []struct {
		name       string
		render     rest.ErrorHandler
		wantStatus int
		wantBody   string
	}{
		{
			name: "keeps mapped status for direct reply",
			render: func(c *rest.Context, _ error) error {
				return c.JSON(map[string]string{"error": "missing"})
			},
			wantStatus: http.StatusNotFound,
			wantBody:   `{"error":"missing"}`,
		},
		{
			name: "explicit reply status overrides mapping",
			render: func(c *rest.Context, _ error) error {
				return c.JSON(map[string]string{"error": "missing"}).Status(http.StatusGone)
			},
			wantStatus: http.StatusGone,
			wantBody:   `{"error":"missing"}`,
		},
		{
			name: "reply status overrides mapping",
			render: func(c *rest.Context, _ error) error {
				return c.JSON(map[string]string{"error": "missing"}).Status(http.StatusAccepted)
			},
			wantStatus: http.StatusAccepted,
			wantBody:   `{"error":"missing"}`,
		},
		{
			name:       "default renderer preserves mapped status",
			render:     rest.DefaultErrorHandler,
			wantStatus: http.StatusNotFound,
			wantBody:   `{"message":"Not Found"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var rendered error
			engine := newEngine(testOptions{Errors: func(e *rest.Errors) {
				assert.Same(t, e, e.Map(errTestMissing, http.StatusNotFound))
				assert.Same(t, e, e.Handler(func(c *rest.Context, err error) error {
					rendered = err

					return test.render(c, err)
				}))
			}})
			engine.Get("/", func(*rest.Context) error {
				return fmt.Errorf("lookup: %w", errTestMissing)
			})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.JSONEq(t, test.wantBody, resp.Body.String())
			assert.ErrorIs(t, rendered, errTestMissing)
		})
	}
}

func TestErrorsHandlerRejectsNilRenderer(t *testing.T) {
	assert.PanicsWithValue(t, "rest: error renderer is nil", func() {
		middleware.Errors(func(e *rest.Errors) { e.Handler(nil) })
	})
}

func TestErrorsMiddlewareRunsRendererOnceForWrappedError(t *testing.T) {
	var (
		renders int
		seen    error
	)
	engine := newEngine(testOptions{Errors: func(e *rest.Errors) {
		e.Map(errTestConflict, http.StatusConflict)
		e.Handler(func(c *rest.Context, err error) error {
			renders++
			seen = err

			return c.JSON(map[string]string{"error": "conflict"})
		})
	}})
	engine.Get("/", func(*rest.Context) error { return errTestConflict }).Middleware(
		func(c *rest.Context, next rest.Handler) error {
			return fmt.Errorf("session boundary: %w", next(c))
		},
	)

	resp := serve(engine, http.MethodGet, "/", "", "")
	assert.Equal(t, http.StatusConflict, resp.Code)
	assert.JSONEq(t, `{"error":"conflict"}`, resp.Body.String())
	assert.Equal(t, 1, renders)
	require.Error(t, seen)
	assert.ErrorIs(t, seen, errTestConflict)
	assert.NotErrorIs(t, seen, errTestMissing)
	assert.NotErrorIs(t, seen, errTestUpstream)
}

func TestErrorsHandlerFailureFallsBack(t *testing.T) {
	tests := []struct {
		name   string
		render rest.ErrorHandler
	}{
		{
			name: "renderer returns error",
			render: func(*rest.Context, error) error {
				return errors.New("renderer failed")
			},
		},
		{
			name: "renderer returns failed reply",
			render: func(c *rest.Context, _ error) error {
				return c.JSON(make(chan int))
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			renders := 0
			engine := newEngine(testOptions{Errors: func(e *rest.Errors) {
				e.Map(errTestMissing, http.StatusNotFound)
				e.Handler(func(c *rest.Context, err error) error {
					renders++

					return test.render(c, err)
				})
			}})
			engine.Get("/", func(*rest.Context) error { return errTestMissing })

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, http.StatusInternalServerError, resp.Code)
			assert.JSONEq(t, `{"message":"Internal Server Error"}`, resp.Body.String())
			assert.Equal(t, 1, renders)
		})
	}
}

func TestErrorStatusResolution(t *testing.T) {
	invalid := validation.Errors{{Field: "email", Messages: []string{"is required"}}}
	const (
		internalBody     = `{"message":"Internal Server Error"}`
		tooLargeBody     = `{"message":"Request Entity Too Large"}`
		invalidInputBody = `{"message":"The given data was invalid.","errors":{"email":["is required"]}}`
	)
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
		secret     string
	}{
		{
			name:       "plain error hides detail",
			err:        errors.New("secret detail"),
			wantStatus: http.StatusInternalServerError,
			wantBody:   internalBody,
			secret:     "secret detail",
		},
		{
			name:       "deadline exceeded",
			err:        fmt.Errorf("query: %w", context.DeadlineExceeded),
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"message":"Service Unavailable"}`,
			secret:     "query:",
		},
		{
			name:       "validation errors",
			err:        invalid,
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   invalidInputBody,
		},
		{
			name:       "wrapped validation errors",
			err:        fmt.Errorf("input: %w", invalid),
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   invalidInputBody,
			secret:     "input:",
		},
		{
			name:       "unprocessable without validation detail",
			err:        rest.Error{Status: http.StatusUnprocessableEntity},
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"message":"Unprocessable Entity"}`,
		},
		{
			name:       "error value carries status and hides cause",
			err:        rest.Error{Status: http.StatusConflict, Err: errTestConflict},
			wantStatus: http.StatusConflict,
			wantBody:   `{"message":"Conflict"}`,
			secret:     "test conflict",
		},
		{
			name:       "validation cause overrides error status",
			err:        rest.Error{Status: http.StatusBadRequest, Err: invalid},
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   invalidInputBody,
		},
		{
			name:       "rest error with non-standard status",
			err:        rest.Error{Status: 499},
			wantStatus: http.StatusInternalServerError,
			wantBody:   internalBody,
		},
		{
			name:       "status coder",
			err:        errorStatusCode{code: http.StatusTeapot},
			wantStatus: http.StatusTeapot,
			wantBody:   `{"message":"I'm a teapot"}`,
			secret:     "status error",
		},
		{
			name:       "wrapped status coder",
			err:        fmt.Errorf("nested: %w", errorStatusCode{code: http.StatusBadGateway}),
			wantStatus: http.StatusBadGateway,
			wantBody:   `{"message":"Bad Gateway"}`,
			secret:     "nested:",
		},
		{
			name:       "status coder with success status",
			err:        errorStatusCode{code: http.StatusOK},
			wantStatus: http.StatusInternalServerError,
			wantBody:   internalBody,
			secret:     "status error",
		},
		{
			name:       "status coder with non-standard status",
			err:        errorStatusCode{code: 499},
			wantStatus: http.StatusInternalServerError,
			wantBody:   internalBody,
			secret:     "status error",
		},
		{
			name:       "max bytes error",
			err:        &http.MaxBytesError{Limit: 4},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantBody:   tooLargeBody,
			secret:     "too large",
		},
		{
			name:       "wrapped max bytes error",
			err:        fmt.Errorf("decode: %w", &http.MaxBytesError{Limit: 4}),
			wantStatus: http.StatusRequestEntityTooLarge,
			wantBody:   tooLargeBody,
			secret:     "decode:",
		},
		{
			name:       "too many fields",
			err:        fmt.Errorf("form: %w", rest.ErrTooManyFields),
			wantStatus: http.StatusRequestEntityTooLarge,
			wantBody:   tooLargeBody,
			secret:     "form:",
		},
		{
			name:       "too many files",
			err:        rest.ErrTooManyFiles,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantBody:   tooLargeBody,
			secret:     "too many uploaded",
		},
		{
			name:       "uploads too large",
			err:        rest.ErrUploadsTooLarge,
			wantStatus: http.StatusRequestEntityTooLarge,
			wantBody:   tooLargeBody,
			secret:     "uploads exceed",
		},
		{
			name:       "network timeout",
			err:        fmt.Errorf("dial: %w", errorTimeout{timeout: true}),
			wantStatus: http.StatusRequestTimeout,
			wantBody:   `{"message":"Request Timeout"}`,
			secret:     "dial:",
		},
		{
			name:       "network error without timeout",
			err:        errorTimeout{timeout: false},
			wantStatus: http.StatusInternalServerError,
			wantBody:   internalBody,
			secret:     "network failure",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine()
			engine.Get("/", func(*rest.Context) error { return test.err })

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.JSONEq(t, test.wantBody, resp.Body.String())
			assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
			if test.secret != "" {
				assert.NotContains(t, resp.Body.String(), test.secret)
			}
		})
	}
}

func TestDefaultErrorHandler(t *testing.T) {
	invalid := validation.Errors{{Field: "email", Messages: []string{"is required"}}}
	tests := []struct {
		name         string
		policy       func(*rest.Errors)
		route        func(*rest.Router)
		wantStatus   int
		wantBody     string
		wantHeaders  map[string]string
		absentHeader []string
	}{
		{
			name: "resolves status for fresh response",
			route: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					return rest.DefaultErrorHandler(c, errTestUpstream)
				})
			},
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"message":"Internal Server Error"}`,
		},
		{
			name: "preserves mapped status",
			policy: func(e *rest.Errors) {
				e.Map(errTestMissing, http.StatusNotFound).Handler(rest.DefaultErrorHandler)
			},
			route: func(r *rest.Router) {
				r.Get("/", func(*rest.Context) error { return errTestMissing })
			},
			wantStatus: http.StatusNotFound,
			wantBody:   `{"message":"Not Found"}`,
		},
		{
			name: "replaces status of previous reply",
			route: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					c.JSON(map[string]string{"stale": "reply"}).Status(http.StatusTeapot)

					return rest.DefaultErrorHandler(c, errors.New("boom"))
				})
			},
			wantStatus: http.StatusInternalServerError,
			wantBody:   `{"message":"Internal Server Error"}`,
		},
		{
			name: "replaces previous reply and retracts generated headers",
			route: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					c.Redirect("/stale")

					return rest.DefaultErrorHandler(c, errTestUpstream)
				})
			},
			wantStatus:   http.StatusInternalServerError,
			wantBody:     `{"message":"Internal Server Error"}`,
			absentHeader: []string{"Location"},
		},
		{
			name: "keeps user owned headers",
			route: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					c.Header().Set("X-Request-ID", "req-1")

					return rest.DefaultErrorHandler(c, errTestUpstream)
				})
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    `{"message":"Internal Server Error"}`,
			wantHeaders: map[string]string{"X-Request-ID": "req-1"},
		},
		{
			name: "renders validation detail",
			route: func(r *rest.Router) {
				r.Get("/", func(c *rest.Context) error {
					return rest.DefaultErrorHandler(c, invalid)
				})
			},
			wantStatus: http.StatusUnprocessableEntity,
			wantBody:   `{"message":"The given data was invalid.","errors":{"email":["is required"]}}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{Errors: test.policy, Routes: test.route})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.JSONEq(t, test.wantBody, resp.Body.String())
			assert.Equal(t, "application/json", resp.Header().Get("Content-Type"))
			for key, want := range test.wantHeaders {
				assert.Equal(t, want, resp.Header().Get(key))
			}
			for _, key := range test.absentHeader {
				assert.Empty(t, resp.Header().Get(key))
			}
		})
	}
}

func TestDefaultErrorHandlerRejectsCommittedResponse(t *testing.T) {
	var got error
	engine := newEngine()
	engine.Get("/", func(c *rest.Context) error {
		c.WriteHeader(http.StatusAccepted)
		got = rest.DefaultErrorHandler(c, errTestUpstream)

		return nil
	})

	resp := serve(engine, http.MethodGet, "/", "", "")
	assert.Equal(t, http.StatusAccepted, resp.Code)
	assert.Empty(t, resp.Body.String())
	assert.ErrorIs(t, got, rest.ErrResponseCommitted)
}

func TestOuterResponseReplacesRouterError(t *testing.T) {
	tests := []struct {
		name      string
		allow     string
		after     func(*rest.Context) error
		wantCode  int
		wantBody  string
		wantAllow string
	}{
		{
			name: "success retracts Allow",
			after: func(c *rest.Context) error {
				return c.JSON(map[string]bool{"fallback": true})
			},
			wantCode: http.StatusOK,
			wantBody: `{"fallback":true}`,
		},
		{
			name:  "explicit Allow survives",
			allow: "CUSTOM",
			after: func(c *rest.Context) error {
				return c.JSON(map[string]bool{"fallback": true})
			},
			wantCode:  http.StatusOK,
			wantBody:  `{"fallback":true}`,
			wantAllow: "CUSTOM",
		},
		{
			name: "new error renders 500",
			after: func(*rest.Context) error {
				return errTestConflict
			},
			wantCode: http.StatusInternalServerError,
			wantBody: `{"message":"Internal Server Error"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine(testOptions{
				Middleware: func(chain *[]rest.Middleware) {
					*chain = append(*chain, func(c *rest.Context, next rest.Handler) error {
						if test.allow != "" {
							c.Header().Set("Allow", test.allow)
						}
						_ = next(c)

						return test.after(c)
					})
				},
			})
			engine.Get("/only", func(c *rest.Context) error { return c.NoContent() })

			resp := serve(engine, http.MethodPost, "/only", "", "")
			assert.Equal(t, test.wantCode, resp.Code)
			assert.JSONEq(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantAllow, resp.Header().Get("Allow"))
		})
	}
}
