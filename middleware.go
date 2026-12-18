package luna

import "github.com/Cappucci-no/luna/rest"

// Middleware configures application-level HTTP middleware and the trusted
// reverse proxies used to determine client IP addresses.
type Middleware struct {
	Global  rest.Chain
	Proxies []string
}
