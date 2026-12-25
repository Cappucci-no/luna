package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/Cappucci-no/luna/rest"
)

// RecoveryConfig configures panic recovery.
type RecoveryConfig struct {
	// Logger receives panic records. A nil Logger uses slog.Default.
	Logger *slog.Logger
}

// Recovery logs a handler panic with its stack, answers 500 while the response
// is uncommitted, and aborts the connection after commitment.
// It panics if given more than one RecoveryConfig.
//
//	app := rest.New(rest.Options{Middleware: []rest.Middleware{
//		middleware.Recovery(),
//		middleware.Recovery(middleware.RecoveryConfig{Logger: logger}),
//	}})
func Recovery(options ...RecoveryConfig) rest.Middleware {
	if len(options) > 1 {
		panic("middleware: Recovery accepts at most one RecoveryConfig")
	}

	var config RecoveryConfig
	if len(options) == 1 {
		config = options[0]
	}
	logger := loggerOrDefault(config.Logger)

	return func(c *rest.Context, next rest.Handler) (err error) {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			if recovered == http.ErrAbortHandler {
				panic(recovered)
			}

			logger.ErrorContext(c.Req.Context(), "request panic",
				slog.Any("panic", recovered),
				slog.String("stack", string(debug.Stack())),
			)
			if c.Resp.Committed() {
				panic(http.ErrAbortHandler)
			}

			err = rest.DefaultErrorHandler(c, rest.Error{Status: http.StatusInternalServerError})
		}()

		return next(c)
	}
}
