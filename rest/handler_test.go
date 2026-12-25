package rest_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
)

func handlerTrace(log *[]string, name string) rest.Middleware {
	return func(c *rest.Context, next rest.Handler) error {
		*log = append(*log, name+":before")
		err := next(c)
		if err != nil {
			*log = append(*log, name+":after:error")
		} else {
			*log = append(*log, name+":after:nil")
		}

		return err
	}
}

func TestWrapHandler(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		target      string
		body        string
		handler     http.Handler
		wantStatus  int
		wantBody    string
		wantHeaders map[string]string
	}{
		{
			name:   "passes request and writes response",
			method: http.MethodPost,
			target: "/wrapped?q=1",
			body:   "payload",
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestBody, _ := io.ReadAll(r.Body)
				w.Header().Set("X-Wrapped", r.URL.Query().Get("q"))
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.RequestURI(), requestBody)
			}),
			wantStatus:  http.StatusCreated,
			wantBody:    "POST /wrapped?q=1 payload",
			wantHeaders: map[string]string{"X-Wrapped": "1"},
		},
		{
			name:   "implicit status on write",
			method: http.MethodGet,
			target: "/wrapped",
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("ok"))
			}),
			wantStatus: http.StatusOK,
			wantBody:   "ok",
		},
		{
			name:   "commits nothing as 200",
			method: http.MethodGet,
			target: "/wrapped",
			handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			}),
			wantStatus: http.StatusOK,
			wantBody:   "",
		},
		{
			name:   "preserves no content",
			method: http.MethodGet,
			target: "/wrapped",
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			}),
			wantStatus: http.StatusNoContent,
			wantBody:   "",
		},
		{
			name:   "redirect",
			method: http.MethodGet,
			target: "/wrapped",
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "/next")
				w.WriteHeader(http.StatusFound)
			}),
			wantStatus:  http.StatusFound,
			wantBody:    "",
			wantHeaders: map[string]string{"Location": "/next"},
		},
		{
			name:   "first status wins",
			method: http.MethodGet,
			target: "/wrapped",
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusCreated)
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("kept"))
			}),
			wantStatus: http.StatusCreated,
			wantBody:   "kept",
		},
		{
			name:   "error status",
			method: http.MethodGet,
			target: "/wrapped",
			handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte("busy"))
			}),
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   "busy",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				observedErr    error
				observedStatus int
				committed      bool
			)
			engine := newEngine(testOptions{Middleware: func(chain *rest.Chain) {
				chain.Append(func(c *rest.Context, next rest.Handler) error {
					observedErr = next(c)
					observedStatus = c.StatusCode()
					committed = c.Resp.Committed()

					return observedErr
				})
			}})
			engine.Any("/wrapped", rest.WrapHandler(test.handler))

			resp := serve(engine, test.method, test.target, "", test.body)
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			for key, want := range test.wantHeaders {
				assert.Equal(t, want, resp.Header().Get(key))
			}
			assert.NoError(t, observedErr)
			assert.Equal(t, test.wantStatus, observedStatus)
			assert.True(t, committed)
		})
	}
}

func TestWrapHandlerRejectsCommittedResponse(t *testing.T) {
	tests := []struct {
		name   string
		status int
	}{
		{"committed ok", http.StatusOK},
		{"committed created", http.StatusCreated},
		{"committed no content", http.StatusNoContent},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var (
				called bool
				got    error
			)
			wrapped := rest.WrapHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				called = true
			}))
			engine := newEngine()
			engine.Get("/", func(c *rest.Context) error {
				c.WriteHeader(test.status)
				got = wrapped(c)

				return nil
			})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.status, resp.Code)
			assert.Empty(t, resp.Body.String())
			assert.ErrorIs(t, got, rest.ErrResponseCommitted)
			assert.False(t, called)
		})
	}
}

func TestChainOrder(t *testing.T) {
	const handlerEntry = "handler"
	tests := []struct {
		name     string
		start    []string
		append   []string
		prepend  []string
		wantLogs []string
	}{
		{
			name:     "append to nil chain",
			append:   []string{"a", "b"},
			wantLogs: []string{"a:before", "b:before", handlerEntry, "b:after:nil", "a:after:nil"},
		},
		{
			name:     "append keeps existing entries",
			start:    []string{"base"},
			append:   []string{"a", "b"},
			wantLogs: []string{"base:before", "a:before", "b:before", handlerEntry, "b:after:nil", "a:after:nil", "base:after:nil"},
		},
		{
			name:     "append with no entries",
			start:    []string{"base"},
			wantLogs: []string{"base:before", handlerEntry, "base:after:nil"},
		},
		{
			name:     "prepend to nil chain",
			prepend:  []string{"a", "b"},
			wantLogs: []string{"a:before", "b:before", handlerEntry, "b:after:nil", "a:after:nil"},
		},
		{
			name:     "prepend puts entries before existing chain",
			start:    []string{"base"},
			prepend:  []string{"a", "b"},
			wantLogs: []string{"a:before", "b:before", "base:before", handlerEntry, "base:after:nil", "b:after:nil", "a:after:nil"},
		},
		{
			name:     "prepend with no entries",
			start:    []string{"base"},
			wantLogs: []string{"base:before", handlerEntry, "base:after:nil"},
		},
		{
			name:     "append then prepend combine",
			start:    []string{"base"},
			append:   []string{"tail"},
			prepend:  []string{"head", "next"},
			wantLogs: []string{"head:before", "next:before", "base:before", "tail:before", handlerEntry, "tail:after:nil", "base:after:nil", "next:after:nil", "head:after:nil"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs []string
			chain := make(rest.Chain, 0, len(test.start)+len(test.append)+len(test.prepend))
			for _, name := range test.start {
				chain = append(chain, handlerTrace(&logs, name))
			}
			appendMiddleware := make([]rest.Middleware, 0, len(test.append))
			for _, name := range test.append {
				appendMiddleware = append(appendMiddleware, handlerTrace(&logs, name))
			}
			prependMiddleware := make([]rest.Middleware, 0, len(test.prepend))
			for _, name := range test.prepend {
				prependMiddleware = append(prependMiddleware, handlerTrace(&logs, name))
			}

			chain.Append(appendMiddleware...)
			chain.Prepend(prependMiddleware...)

			engine := rest.New(rest.Options{Middleware: chain})
			engine.Get("/", func(c *rest.Context) error {
				logs = append(logs, handlerEntry)

				return c.NoContent()
			})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, http.StatusNoContent, resp.Code)
			assert.Equal(t, test.wantLogs, logs)
		})
	}
}

func TestNewRejectsNilMiddleware(t *testing.T) {
	identity := func(c *rest.Context, next rest.Handler) error { return next(c) }
	tests := []struct {
		name       string
		middleware []rest.Middleware
		wantPanic  string
	}{
		{
			name:       "nil first entry",
			middleware: []rest.Middleware{nil},
			wantPanic:  "rest: global middleware invalid: middleware 0 is nil",
		},
		{
			name:       "nil later entry reports index",
			middleware: []rest.Middleware{identity, identity, nil},
			wantPanic:  "rest: global middleware invalid: middleware 2 is nil",
		},
		{
			name:       "valid chain",
			middleware: []rest.Middleware{identity, identity},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if test.wantPanic != "" {
				assert.PanicsWithError(t, test.wantPanic, func() {
					rest.New(rest.Options{Middleware: test.middleware})
				})
				return
			}
			assert.NotPanics(t, func() {
				rest.New(rest.Options{Middleware: test.middleware})
			})
		})
	}
}

func TestRouteRejectsNilMiddleware(t *testing.T) {
	identity := func(c *rest.Context, next rest.Handler) error { return next(c) }
	tests := []struct {
		name         string
		middleware   []rest.Middleware
		wantStatus   int
		wantBody     string
		wantExecuted bool
	}{
		{
			name:       "nil first entry fails compilation",
			middleware: []rest.Middleware{nil},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   "Service Unavailable\n",
		},
		{
			name:       "nil later entry fails compilation",
			middleware: []rest.Middleware{identity, nil},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   "Service Unavailable\n",
		},
		{
			name:         "valid chain executes",
			middleware:   []rest.Middleware{identity},
			wantStatus:   http.StatusNoContent,
			wantBody:     "",
			wantExecuted: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			executed := false
			engine := newEngine()
			engine.Get("/", func(c *rest.Context) error {
				executed = true

				return c.NoContent()
			}).Middleware(test.middleware...)

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			assert.Equal(t, test.wantExecuted, executed)
		})
	}
}

func TestHandlerThrough(t *testing.T) {
	const internalBody = `{"message":"Internal Server Error"}`
	tests := []struct {
		name         string
		middleware   func(*[]string) rest.Chain
		handler      func(*rest.Context, *[]string) error
		wantStatus   int
		wantBody     string
		wantErr      error
		wantErrType  any
		wantErrText  string
		wantTrace    []string
		withoutChain bool
	}{
		{
			name: "no middleware runs handler and unwraps reply",
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.Text("ok")
			},
			wantStatus:   http.StatusOK,
			wantBody:     "ok",
			wantTrace:    []string{"handler"},
			withoutChain: true,
		},
		{
			name: "runs middleware in declared order",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{handlerTrace(logs, "outer"), handlerTrace(logs, "inner")}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.JSON(map[string]string{"ok": "true"})
			},
			wantStatus: http.StatusOK,
			wantBody:   `{"ok":"true"}`,
			wantTrace:  []string{"outer:before", "inner:before", "handler", "inner:after:nil", "outer:after:nil"},
		},
		{
			name: "middleware stops chain with reply",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{
					handlerTrace(logs, "outer"),
					func(c *rest.Context, _ rest.Handler) error {
						*logs = append(*logs, "blocker:before")

						return c.Text("denied").Status(http.StatusUnauthorized)
					},
					handlerTrace(logs, "never"),
				}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.Text("ok")
			},
			wantStatus: http.StatusUnauthorized,
			wantBody:   "denied",
			wantTrace:  []string{"outer:before", "blocker:before", "outer:after:nil"},
		},
		{
			name: "middleware stops chain with nil",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{
					handlerTrace(logs, "outer"),
					func(c *rest.Context, _ rest.Handler) error {
						*logs = append(*logs, "blocker:before")
						c.Status(http.StatusNoContent)

						return nil
					},
					handlerTrace(logs, "never"),
				}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.Text("ok")
			},
			wantStatus: http.StatusNoContent,
			wantBody:   "",
			wantTrace:  []string{"outer:before", "blocker:before", "outer:after:nil"},
		},
		{
			name: "middleware error propagates to outer layers",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{
					handlerTrace(logs, "outer"),
					func(*rest.Context, rest.Handler) error {
						*logs = append(*logs, "rejecter:before")

						return errTestConflict
					},
					handlerTrace(logs, "never"),
				}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.Text("ok")
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    internalBody,
			wantErr:     errTestConflict,
			wantErrText: "test conflict",
			wantTrace:   []string{"outer:before", "rejecter:before", "outer:after:error"},
		},
		{
			name: "outer middleware replaces reply",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{func(c *rest.Context, next rest.Handler) error {
					*logs = append(*logs, "outer:before")
					err := next(c)
					if err != nil {
						*logs = append(*logs, "outer:after:error")
					} else {
						*logs = append(*logs, "outer:after:nil")
					}

					return c.Text("outer").Status(http.StatusAccepted)
				}}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.Text("inner")
			},
			wantStatus: http.StatusAccepted,
			wantBody:   "outer",
			wantTrace:  []string{"outer:before", "handler", "outer:after:nil"},
		},
		{
			name: "outer middleware error replaces staged reply",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{func(c *rest.Context, next rest.Handler) error {
					*logs = append(*logs, "outer:before")
					err := next(c)
					if err != nil {
						*logs = append(*logs, "outer:after:error")
					} else {
						*logs = append(*logs, "outer:after:nil")
					}

					return errTestConflict
				}}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.Text("ok")
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    internalBody,
			wantErr:     errTestConflict,
			wantErrText: "test conflict",
			wantTrace:   []string{"outer:before", "handler", "outer:after:nil"},
		},
		{
			name: "handler business error passes through wrapped",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{handlerTrace(logs, "outer")}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return fmt.Errorf("wrapped: %w", errTestUpstream)
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    internalBody,
			wantErr:     errTestUpstream,
			wantErrText: "wrapped: test upstream",
			wantTrace:   []string{"outer:before", "handler", "outer:after:error"},
		},
		{
			name: "handler failed reply is unwrapped",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{handlerTrace(logs, "outer")}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.JSON(make(chan int))
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    internalBody,
			wantErrType: &json.UnsupportedTypeError{},
			wantErrText: "json: unsupported type: chan int",
			wantTrace:   []string{"outer:before", "handler", "outer:after:error"},
		},
		{
			name: "middleware failed reply is unwrapped",
			middleware: func(logs *[]string) rest.Chain {
				return rest.Chain{
					handlerTrace(logs, "outer"),
					func(c *rest.Context, _ rest.Handler) error {
						*logs = append(*logs, "broken:before")

						return c.JSON(make(chan int))
					},
				}
			},
			handler: func(c *rest.Context, logs *[]string) error {
				*logs = append(*logs, "handler")

				return c.Text("ok")
			},
			wantStatus:  http.StatusInternalServerError,
			wantBody:    internalBody,
			wantErrType: &json.UnsupportedTypeError{},
			wantErrText: "json: unsupported type: chan int",
			wantTrace:   []string{"outer:before", "broken:before", "outer:after:error"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs []string
			var middlewares rest.Chain
			if test.middleware != nil {
				middlewares = test.middleware(&logs)
			}
			raw := rest.Handler(func(c *rest.Context) error { return test.handler(c, &logs) })
			var wrapped rest.Handler
			if test.withoutChain {
				wrapped = raw.Through()
			} else {
				wrapped = raw.Through(middlewares...)
			}

			var got error
			engine := newEngine()
			engine.Get("/", func(c *rest.Context) error {
				got = wrapped(c)

				return got
			})

			resp := serve(engine, http.MethodGet, "/", "", "")
			assert.Equal(t, test.wantTrace, logs)
			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			switch {
			case test.wantErr != nil:
				assert.ErrorIs(t, got, test.wantErr)
			case test.wantErrType != nil:
				assert.IsType(t, test.wantErrType, got)
			default:
				assert.NoError(t, got)
			}
			if test.wantErrText != "" {
				require.Error(t, got)
				assert.EqualError(t, got, test.wantErrText)
			}
		})
	}
}
