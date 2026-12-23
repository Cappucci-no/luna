package rest

import (
	"context"
)

// RequestIDHeader is the HTTP header used to read an incoming request ID and
// return the active request ID on responses.
const RequestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestID returns the request ID carried by ctx, or "" when ctx is not
// associated with an HTTP request.
//
//	id := rest.RequestID(c.Req.Context())
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)

	return id
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}
