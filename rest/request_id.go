package rest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
)

// RequestIDHeader is the HTTP header used to read an incoming request ID and
// return the active request ID on responses.
const RequestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestID returns the request ID carried by ctx, or "" when ctx is not
// associated with an HTTP request.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)

	return id
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func requestID(header http.Header) string {
	if values := header[RequestIDHeader]; len(values) > 0 && isReasonableID(values[0]) {
		return values[0]
	}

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
