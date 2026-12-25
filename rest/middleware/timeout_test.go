package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

type timeoutProbe struct {
	ctx         context.Context
	deadline    time.Time
	hasDeadline bool
}

func timeoutAwait(t *testing.T, ctx context.Context) {
	t.Helper()

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		require.FailNow(t, "context was not canceled or expired")
	}
}

func timeoutCapture(c *rest.Context, p *timeoutProbe) {
	p.ctx = c.Req.Context()
	p.deadline, p.hasDeadline = p.ctx.Deadline()
}

func timeoutCanceledIncoming() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	return ctx, func() {}
}

func TestTimeout(t *testing.T) {
	conflict := errors.New("conflict")
	const (
		serviceUnavailableBody = `{"message":"Service Unavailable"}`
		internalErrorBody      = `{"message":"Internal Server Error"}`
	)

	tests := []struct {
		name          string
		timeout       time.Duration
		incoming      func() (context.Context, context.CancelFunc)
		errorsOutside bool
		handler       func(t *testing.T, c *rest.Context, p *timeoutProbe) error
		wantStatus    int
		wantBody      string
		check         func(t *testing.T, p *timeoutProbe, incoming context.Context)
	}{
		{
			name:    "applies deadline and cancels after request",
			timeout: time.Hour,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				return c.Text("ok")
			},
			wantStatus: http.StatusOK,
			wantBody:   "ok",
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				require.True(t, p.hasDeadline)
				assert.NotNil(t, p.ctx.Done())
				remaining := time.Until(p.deadline)
				assert.Greater(t, remaining, 50*time.Minute)
				assert.LessOrEqual(t, remaining, time.Hour)
				assert.ErrorIs(t, p.ctx.Err(), context.Canceled)
			},
		},
		{
			name:    "zero timeout leaves context without deadline",
			timeout: 0,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				return c.Text("ok")
			},
			wantStatus: http.StatusOK,
			wantBody:   "ok",
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.False(t, p.hasDeadline)
				assert.Nil(t, p.ctx.Done())
				assert.NoError(t, p.ctx.Err())
			},
		},
		{
			name:    "negative timeout leaves context without deadline",
			timeout: -time.Second,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				return c.Text("ok")
			},
			wantStatus: http.StatusOK,
			wantBody:   "ok",
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.False(t, p.hasDeadline)
				assert.Nil(t, p.ctx.Done())
				assert.NoError(t, p.ctx.Err())
			},
		},
		{
			name:    "zero timeout preserves enclosing deadline",
			timeout: 0,
			incoming: func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(time.Hour))
			},
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				return c.Text("ok")
			},
			wantStatus: http.StatusOK,
			wantBody:   "ok",
			check: func(t *testing.T, p *timeoutProbe, incoming context.Context) {
				require.True(t, p.hasDeadline)
				want, ok := incoming.Deadline()
				require.True(t, ok)
				assert.True(t, p.deadline.Equal(want))
				assert.NoError(t, incoming.Err())
			},
		},
		{
			name:    "negative timeout preserves enclosing deadline",
			timeout: -time.Second,
			incoming: func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(time.Hour))
			},
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				return c.Text("ok")
			},
			wantStatus: http.StatusOK,
			wantBody:   "ok",
			check: func(t *testing.T, p *timeoutProbe, incoming context.Context) {
				require.True(t, p.hasDeadline)
				want, ok := incoming.Deadline()
				require.True(t, ok)
				assert.True(t, p.deadline.Equal(want))
				assert.NoError(t, incoming.Err())
			},
		},
		{
			name:    "tightens later enclosing deadline",
			timeout: 30 * time.Second,
			incoming: func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(time.Hour))
			},
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				return c.Text("ok")
			},
			wantStatus: http.StatusOK,
			wantBody:   "ok",
			check: func(t *testing.T, p *timeoutProbe, incoming context.Context) {
				require.True(t, p.hasDeadline)
				parent, ok := incoming.Deadline()
				require.True(t, ok)
				assert.True(t, p.deadline.Before(parent))
				remaining := time.Until(p.deadline)
				assert.Greater(t, remaining, 25*time.Second)
				assert.LessOrEqual(t, remaining, 30*time.Second)
			},
		},
		{
			name:    "keeps earlier enclosing deadline and reports expiry",
			timeout: time.Hour,
			incoming: func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(30*time.Millisecond))
			},
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				timeoutAwait(t, p.ctx)
				return nil
			},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   serviceUnavailableBody,
			check: func(t *testing.T, p *timeoutProbe, incoming context.Context) {
				require.True(t, p.hasDeadline)
				parent, ok := incoming.Deadline()
				require.True(t, ok)
				assert.True(t, p.deadline.Equal(parent))
				assert.ErrorIs(t, p.ctx.Err(), context.DeadlineExceeded)
			},
		},
		{
			name:    "returns deadline exceeded after handler returns nil",
			timeout: 20 * time.Millisecond,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				timeoutAwait(t, p.ctx)
				return nil
			},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   serviceUnavailableBody,
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.ErrorIs(t, p.ctx.Err(), context.DeadlineExceeded)
			},
		},
		{
			name:    "returns deadline error from handler",
			timeout: 20 * time.Millisecond,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				timeoutAwait(t, p.ctx)
				return p.ctx.Err()
			},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   serviceUnavailableBody,
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.ErrorIs(t, p.ctx.Err(), context.DeadlineExceeded)
			},
		},
		{
			name:    "replaces reply declared after deadline",
			timeout: 20 * time.Millisecond,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				timeoutAwait(t, p.ctx)
				return c.JSON(map[string]string{"late": "yes"})
			},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   serviceUnavailableBody,
		},
		{
			name:    "handler error wins over expired deadline",
			timeout: time.Hour,
			incoming: func() (context.Context, context.CancelFunc) {
				return context.WithDeadline(context.Background(), time.Now().Add(30*time.Millisecond))
			},
			errorsOutside: true,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				timeoutAwait(t, p.ctx)
				return conflict
			},
			wantStatus: http.StatusConflict,
			wantBody:   `{"error":"conflict"}`,
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.ErrorIs(t, p.ctx.Err(), context.DeadlineExceeded)
			},
		},
		{
			name:          "handler error passes through before deadline",
			timeout:       time.Hour,
			errorsOutside: true,
			handler:       func(*testing.T, *rest.Context, *timeoutProbe) error { return conflict },
			wantStatus:    http.StatusConflict,
			wantBody:      `{"error":"conflict"}`,
		},
		{
			name:     "propagates canceled request context",
			timeout:  time.Hour,
			incoming: timeoutCanceledIncoming,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				require.ErrorIs(t, p.ctx.Err(), context.Canceled)
				return nil
			},
			wantStatus: http.StatusInternalServerError,
			wantBody:   internalErrorBody,
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.ErrorIs(t, p.ctx.Err(), context.Canceled)
			},
		},
		{
			name:     "non-positive timeout still reports canceled context",
			timeout:  0,
			incoming: timeoutCanceledIncoming,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				return nil
			},
			wantStatus: http.StatusInternalServerError,
			wantBody:   internalErrorBody,
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.ErrorIs(t, p.ctx.Err(), context.Canceled)
			},
		},
		{
			name:          "handler error wins over canceled context",
			timeout:       0,
			errorsOutside: true,
			incoming:      timeoutCanceledIncoming,
			handler: func(t *testing.T, c *rest.Context, p *timeoutProbe) error {
				timeoutCapture(c, p)
				assert.ErrorIs(t, p.ctx.Err(), context.Canceled)
				return conflict
			},
			wantStatus: http.StatusConflict,
			wantBody:   `{"error":"conflict"}`,
			check: func(t *testing.T, p *timeoutProbe, _ context.Context) {
				assert.ErrorIs(t, p.ctx.Err(), context.Canceled)
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			incoming := context.Background()
			cancel := func() {}
			if test.incoming != nil {
				incoming, cancel = test.incoming()
			}
			t.Cleanup(cancel)

			var mws []rest.Middleware
			if test.errorsOutside {
				mws = append(mws, middleware.Errors(func(e *rest.Errors) {
					e.Map(conflict, http.StatusConflict)
					e.Handler(func(c *rest.Context, err error) error {
						if !errors.Is(err, conflict) {
							return rest.DefaultErrorHandler(c, err)
						}
						return c.JSON(map[string]string{"error": "conflict"})
					})
				}))
			}
			mws = append(mws, middleware.Timeout(test.timeout))

			engine := rest.New(rest.Options{Middleware: mws})
			var probe timeoutProbe
			engine.Get("/", func(c *rest.Context) error {
				return test.handler(t, c, &probe)
			})

			req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(incoming)
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
			if test.check != nil {
				test.check(t, &probe, incoming)
			}
		})
	}
}
