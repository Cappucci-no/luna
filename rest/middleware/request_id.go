package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	"github.com/Cappucci-no/luna/rest"
)

// RequestIDHeader is the HTTP header that carries the request ID.
const RequestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestIDFrom returns the request ID stored by RequestID, or "" when absent.
//
//	id := middleware.RequestIDFrom(c.Req.Context())
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)

	return id
}

// withRequestID attaches id to ctx for RequestIDFrom.
func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID preserves a reasonable incoming request ID or generates a new one.
// It stores the ID in the request context and echoes it in the response header.
//
//	chain.Append(middleware.RequestID())
func RequestID() rest.Middleware {
	return func(c *rest.Context, next rest.Handler) error {
		id := c.Req.Header(RequestIDHeader)
		if !isReasonableID(id) {
			id = generateRequestID()
		}
		c.Req.SetContext(withRequestID(c.Req.Context(), id))
		c.Header().Set(RequestIDHeader, id)

		return next(c)
	}
}

func generateRequestID() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

// isReasonableID reports whether a client's ID is safe to log and echo.
func isReasonableID(id string) bool {
	if len(id) < 1 || len(id) > 128 {
		return false
	}

	for i := 0; i < len(id); i++ {
		c := id[i]
		alphanumeric := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !alphanumeric && c != '-' && c != '_' && c != '.' && c != ':' {
			return false
		}
	}

	return true
}
