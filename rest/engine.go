package rest

import "github.com/Cappucci-no/luna/rest/engine"

// The HTTP contracts live in rest/engine, which imports nothing from this
// package. These aliases keep them reachable through the core and document the
// single dependency direction: implementations depend on core + engine, the core
// depends on engine, and engine depends on neither.
type (
	Engine         = engine.Engine
	Endpoint       = engine.Endpoint
	Pattern        = engine.Pattern
	RequestReader  = engine.RequestReader
	ResponseWriter = engine.ResponseWriter
	Form           = engine.Form
	FormParser     = engine.FormParser
	BodyLimiter    = engine.BodyLimiter
	Flusher        = engine.Flusher
)
