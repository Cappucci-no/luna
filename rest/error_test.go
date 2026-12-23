package rest_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

var (
	errTestMissing  = errors.New("test missing")
	errTestConflict = errors.New("test conflict")
	errTestUpstream = errors.New("test upstream")
)

func TestOuterMiddlewareSeesNormalizedError(t *testing.T) {
	var status int
	var seen error
	mux := newMux(testOptions{Errors: func(e *rest.Errors) {
		e.Map(errTestMissing, http.StatusNotFound)
	}})
	mux.Get("/", func(*rest.Context) error { return errTestMissing }).Middleware(
		func(c *rest.Context, next rest.Handler) error {
			seen = next(c)
			status = c.StatusCode()

			return seen
		},
	)

	response := serve(mux, http.MethodGet, "/", "", "")
	if response.Code != http.StatusNotFound || response.Body.String() != `{"message":"Not Found"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if status != http.StatusNotFound || !errors.Is(seen, errTestMissing) {
		t.Fatalf("middleware: status=%d err=%v", status, seen)
	}
}

func TestCustomErrorRendererKeepsMappedStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		render rest.ErrorHandler
		status int
	}{
		{
			name:   "keeps mapping",
			render: func(c *rest.Context, _ error) error { return c.JSON(map[string]string{"error": "missing"}) },
			status: http.StatusNotFound,
		},
		{
			name: "overrides mapping",
			render: func(c *rest.Context, _ error) error {
				return c.JSON(map[string]string{"error": "missing"}).Status(http.StatusGone)
			},
			status: http.StatusGone,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := newMux(testOptions{Errors: func(e *rest.Errors) {
				e.Map(errTestMissing, http.StatusNotFound)
				e.RenderFor(errTestMissing, tc.render)
			}})
			mux.Get("/", func(*rest.Context) error { return errTestMissing })

			response := serve(mux, http.MethodGet, "/", "", "")
			if response.Code != tc.status || response.Body.String() != `{"error":"missing"}` {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestDefaultErrorHandlerResolution(t *testing.T) {
	t.Run("preserves resolved mapping", func(t *testing.T) {
		mux := newMux(testOptions{Errors: func(e *rest.Errors) {
			e.Map(errTestMissing, http.StatusConflict)
			e.Render = func(c *rest.Context, err error) error {
				return rest.DefaultErrorHandler(c, err)
			}
		}})
		mux.Get("/", func(*rest.Context) error { return errTestMissing })

		response := serve(mux, http.MethodGet, "/", "", "")
		if response.Code != http.StatusConflict || response.Body.String() != `{"message":"Conflict"}` {
			t.Fatalf("response: %d %q", response.Code, response.Body.String())
		}
	})

	t.Run("resolves status for direct handler call", func(t *testing.T) {
		quietLogs(t)
		k := &rest.Kernel{Handler: func(c *rest.Context) error {
			c.Status(http.StatusTeapot)

			return rest.DefaultErrorHandler(c, errors.New("boom"))
		}}

		response := serve(k, http.MethodGet, "/", "", "")
		if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
			t.Fatalf("response: %d %q", response.Code, response.Body.String())
		}
	})
}

func TestLaterSuccessReplacesNormalizedError(t *testing.T) {
	mux := newMux(testOptions{Errors: func(e *rest.Errors) {
		e.Map(errTestMissing, http.StatusConflict)
	}})
	mux.Get("/", func(*rest.Context) error { return errTestMissing }).Middleware(
		func(c *rest.Context, next rest.Handler) error {
			err := next(c)
			if !errors.Is(err, errTestMissing) || c.StatusCode() != http.StatusConflict {
				t.Fatalf("inner error: status=%d err=%v", c.StatusCode(), err)
			}

			return c.JSON(map[string]bool{"fallback": true})
		},
	)

	response := serve(mux, http.MethodGet, "/", "", "")
	if response.Code != http.StatusOK || response.Body.String() != `{"fallback":true}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q", response.Header().Get("Content-Type"))
	}
}

func TestLaterErrorReplacesNormalizedError(t *testing.T) {
	var replacedStatus int
	var finalErr error
	mux := newMux(testOptions{Errors: func(e *rest.Errors) {
		e.Map(errTestMissing, http.StatusNotFound)
		e.Map(errTestUpstream, http.StatusServiceUnavailable)
	}})
	mux.Get("/", func(*rest.Context) error { return errTestMissing }).Middleware(
		func(c *rest.Context, next rest.Handler) error {
			finalErr = next(c)
			replacedStatus = c.StatusCode()

			return finalErr
		},
		func(c *rest.Context, next rest.Handler) error {
			err := next(c)
			if !errors.Is(err, errTestMissing) || c.StatusCode() != http.StatusNotFound {
				t.Fatalf("inner error: status=%d err=%v", c.StatusCode(), err)
			}

			return errTestUpstream
		},
	)

	response := serve(mux, http.MethodGet, "/", "", "")
	if response.Code != http.StatusServiceUnavailable || response.Body.String() != `{"message":"Service Unavailable"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if replacedStatus != http.StatusServiceUnavailable || !errors.Is(finalErr, errTestUpstream) || errors.Is(finalErr, errTestMissing) {
		t.Fatalf("outer error: status=%d err=%v", replacedStatus, finalErr)
	}
}

func TestWrappedHandledErrorIsNotRenderedAgain(t *testing.T) {
	var renders int
	var finalErr error
	mux := newMux(testOptions{Errors: func(e *rest.Errors) {
		e.Map(errTestConflict, http.StatusConflict)
		e.RenderFor(errTestConflict, func(c *rest.Context, _ error) error {
			renders++

			return c.JSON(map[string]string{"error": "conflict"})
		})
	}})
	mux.Get("/", func(*rest.Context) error { return errTestConflict }).Middleware(
		func(c *rest.Context, next rest.Handler) error {
			finalErr = next(c)
			if c.StatusCode() != http.StatusConflict {
				t.Fatalf("final status = %d", c.StatusCode())
			}

			return finalErr
		},
		func(c *rest.Context, next rest.Handler) error {
			return fmt.Errorf("session boundary: %w", next(c))
		},
	)

	response := serve(mux, http.MethodGet, "/", "", "")
	if response.Code != http.StatusConflict || response.Body.String() != `{"error":"conflict"}` || renders != 1 {
		t.Fatalf("response: %d %q renders=%d", response.Code, response.Body.String(), renders)
	}
	if !errors.Is(finalErr, errTestConflict) {
		t.Fatalf("wrapped error: %v", finalErr)
	}
}

func TestJoinedErrorsRenderOnlyUnhandledPart(t *testing.T) {
	var rendered []error
	var finalErr error
	mux := newMux(testOptions{Errors: func(e *rest.Errors) {
		e.Map(errTestMissing, http.StatusNotFound)
		e.Map(errTestConflict, http.StatusConflict)
		e.Render = func(c *rest.Context, err error) error {
			rendered = append(rendered, err)
			if errors.Is(err, errTestConflict) {
				return c.JSON(map[string]string{"error": "conflict"})
			}

			return c.JSON(map[string]string{"error": "missing"})
		}
	}})
	mux.Get("/", func(*rest.Context) error { return errTestMissing }).Middleware(
		func(c *rest.Context, next rest.Handler) error {
			finalErr = next(c)

			return finalErr
		},
		func(c *rest.Context, next rest.Handler) error {
			err := next(c)
			if c.StatusCode() != http.StatusNotFound {
				t.Fatalf("inner status = %d", c.StatusCode())
			}

			return errors.Join(err, errTestConflict)
		},
	)

	response := serve(mux, http.MethodGet, "/", "", "")
	if response.Code != http.StatusConflict || response.Body.String() != `{"error":"conflict"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if len(rendered) != 2 || !errors.Is(rendered[1], errTestConflict) || errors.Is(rendered[1], errTestMissing) {
		t.Fatalf("rendered errors: %v", rendered)
	}
	if !errors.Is(finalErr, errTestMissing) || !errors.Is(finalErr, errTestConflict) {
		t.Fatalf("final error: %v", finalErr)
	}
}

func TestOuterResponseReplacesMethodNotAllowed(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      string
		allow     string
		status    int
		body      string
		wantAllow string
	}{
		{name: "success retracts Allow", mode: "success", status: http.StatusOK, body: `{"fallback":true}`},
		{name: "explicit Allow survives", mode: "success", allow: "CUSTOM", status: http.StatusOK, body: `{"fallback":true}`, wantAllow: "CUSTOM"},
		{name: "new error retracts Allow", mode: "error", status: http.StatusServiceUnavailable, body: `{"message":"Service Unavailable"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var status int
			mux := newMux(testOptions{
				Errors: func(e *rest.Errors) {
					e.Map(errTestConflict, http.StatusServiceUnavailable)
				},
				Middleware: func(chain *rest.Chain) {
					chain.Append(func(c *rest.Context, next rest.Handler) error {
						if tc.allow != "" {
							c.Header().Set("Allow", tc.allow)
						}
						_ = next(c)
						status = c.StatusCode()
						if tc.mode == "error" {
							return errTestConflict
						}

						return c.JSON(map[string]bool{"fallback": true})
					})
				},
			})
			mux.Get("/only", func(c *rest.Context) error { return c.NoContent() })

			response := serve(mux, http.MethodPost, "/only", "", "")
			if response.Code != tc.status || response.Body.String() != tc.body || status != http.StatusMethodNotAllowed {
				t.Fatalf("response: %d %q outer status=%d", response.Code, response.Body.String(), status)
			}
			if got := response.Header().Get("Allow"); got != tc.wantAllow {
				t.Fatalf("Allow = %q, want %q", got, tc.wantAllow)
			}
		})
	}
}

func TestOuterMiddlewareSeesRecoveredPanic(t *testing.T) {
	quietLogs(t)

	var status int
	var seen error
	mux := newMux(testOptions{Middleware: func(chain *rest.Chain) {
		chain.Append(func(c *rest.Context, next rest.Handler) error {
			seen = next(c)
			status = c.StatusCode()

			return seen
		})
	}})
	mux.Get("/", func(*rest.Context) error { panic("boom") })

	response := serve(mux, http.MethodGet, "/", "", "")
	if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
		t.Fatalf("response: %d %q", response.Code, response.Body.String())
	}
	if status != http.StatusInternalServerError || seen == nil {
		t.Fatalf("middleware: status=%d err=%v", status, seen)
	}
}

func TestErrAbortHandlerPropagates(t *testing.T) {
	mux := newMux()
	mux.Get("/", func(*rest.Context) error { panic(http.ErrAbortHandler) })
	handler := mux

	defer func() {
		if recovered := recover(); recovered != http.ErrAbortHandler {
			t.Fatalf("recovered %v", recovered)
		}
	}()

	serve(handler, http.MethodGet, "/", "", "")
	t.Fatal("expected ErrAbortHandler")
}

func TestErrorRendererFailureIsTerminal(t *testing.T) {
	quietLogs(t)

	for _, tc := range []struct {
		name string
		mode string
	}{
		{name: "error", mode: "error"},
		{name: "nil reply", mode: "nil"},
		{name: "panic", mode: "panic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var renders int
			var statuses []int
			mux := newMux(testOptions{Errors: func(e *rest.Errors) {
				e.Map(errTestMissing, http.StatusNotFound)
				e.Render = func(*rest.Context, error) error {
					renders++
					switch tc.mode {
					case "panic":
						panic("renderer panic")
					case "error":
						return errors.New("renderer failed")
					default:
						return nil
					}
				}
			}})
			mux.Get("/", func(*rest.Context) error { return errTestMissing }).Middleware(
				func(c *rest.Context, next rest.Handler) error {
					err := next(c)
					statuses = append(statuses, c.StatusCode())

					return err
				},
				func(c *rest.Context, next rest.Handler) error {
					err := next(c)
					statuses = append(statuses, c.StatusCode())

					return err
				},
			)

			response := serve(mux, http.MethodGet, "/", "", "")
			if response.Code != http.StatusInternalServerError || response.Body.String() != `{"message":"Internal Server Error"}` {
				t.Fatalf("response: %d %q", response.Code, response.Body.String())
			}
			if renders != 1 || len(statuses) != 2 || statuses[0] != 500 || statuses[1] != 500 {
				t.Fatalf("renders=%d statuses=%v", renders, statuses)
			}
		})
	}
}
