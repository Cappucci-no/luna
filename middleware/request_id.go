package middleware

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/Cappucci-no/luna/rest"
)

// RequestID preserves a reasonable incoming request ID or generates a new one.
// It exposes the ID through the request and echoes it in the response header.
//
//	chain.Append(middleware.RequestID())
func RequestID() rest.Middleware {
	return func(c *rest.Context, next rest.Handler) error {
		id := c.Req.Header(rest.RequestIDHeader)
		if !isReasonableID(id) {
			id = generateRequestID()
		}
		c.Req.SetID(id)
		c.Header().Set(rest.RequestIDHeader, id)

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
