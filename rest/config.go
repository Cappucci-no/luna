package rest

import (
	"fmt"
	"io/fs"
	"time"
)

// NoLimit disables one field of Limits. Zero disables it as well, so a route only
// has to name the limits it tightens.
const NoLimit int64 = -1

// Config holds request-processing values: no functions, no runtime dependencies,
// so a caller may derive, compare, or serialize a Config freely. The transport that
// receives the connections is configured by the application, so the address, the
// connection timeouts, and the socket backlog stay outside this type.
type Config struct {
	// Timeout bounds one handler's execution when positive. Zero disables it, and
	// zero is the default: a deadline costs a context and a timer per request
	// (~200ns, 5 allocations), so it is opt-in per route or per application. The
	// transport's own ReadTimeout/WriteTimeout bound a slow connection without a
	// per-request cost. A route overrides it.
	Timeout time.Duration
	// BodyTimeout bounds reading a request body when positive. Zero disables it.
	// The deadline is armed when the handler first reads the body, so a request
	// that never carries one pays nothing for it.
	BodyTimeout time.Duration
	// Limits caps how much a request may carry. A route overrides single fields.
	Limits Limits
	// MultipartMemory is the memory threshold for multipart file parts.
	MultipartMemory int64
	// DisallowUnknownJSONFields rejects input fields absent from the target.
	DisallowUnknownJSONFields bool
	// AccessLog records completed requests.
	AccessLog AccessLog
}

// Limits bounds the shape of one request. Every field is disabled by NoLimit, by
// zero, and by a negative value.
type Limits struct {
	// Body caps the whole request body in bytes.
	Body int64
	// Uploads caps the summed size of multipart file parts in bytes.
	Uploads int64
	// Fields caps the number of form fields.
	Fields int
	// Files caps the number of multipart file parts.
	Files int
}

// merge applies the fields o names over l. A field o leaves at zero keeps l's
// value, so a route only states what it changes.
func (l Limits) merge(o Limits) Limits {
	if o.Body != 0 {
		l.Body = o.Body
	}
	if o.Uploads != 0 {
		l.Uploads = o.Uploads
	}
	if o.Fields != 0 {
		l.Fields = o.Fields
	}
	if o.Files != 0 {
		l.Files = o.Files
	}

	return l
}

// validate rejects settings the request pipeline cannot honour: a negative duration
// would disable a bound the caller meant to set, and a limit below NoLimit is a typo
// rather than a policy.
func (c Config) validate() error {
	if c.Timeout < 0 || c.BodyTimeout < 0 {
		return fmt.Errorf("rest: timeouts must not be negative")
	}
	if c.Limits.Body < NoLimit {
		return ErrInvalidBodyLimit
	}
	if c.Limits.Uploads < NoLimit {
		return fmt.Errorf("rest: upload limit must not be below rest.NoLimit")
	}
	if c.Limits.Fields < int(NoLimit) || c.Limits.Files < int(NoLimit) {
		return fmt.Errorf("rest: form limits must not be below rest.NoLimit")
	}

	return nil
}

// AccessLog records one line per request once its reply is final. It is request
// policy, so it belongs to Config: the REST core is the only layer that knows the
// status a request actually sent, including a status an ErrorHandler produced.
//
// The record carries the request context's attributes, so a request id added by
// middleware appears without this layer knowing the middleware. Requests the
// http.ServeMux answers before reaching a route are not logged; register a route
// for them when they must appear.
type AccessLog struct {
	// Enabled records every completed request.
	Enabled bool
	// SkipPaths are exact request paths left unrecorded, such as "/health".
	SkipPaths []string
}

// IPResolver maps a request's remote address to a client address. Forwarded
// headers must be trusted here.
type IPResolver func(remoteAddr string) string

// Options configures a Mux at construction. Config carries serializable request
// settings; the remaining fields supply runtime dependencies and behavior.
type Options struct {
	Config     func(*Config)
	Routes     func(*Router)
	Middleware func(*Chain)
	// Errors registers error-to-reply mappings. The Mux copies them at
	// construction; unmatched errors use DefaultErrorHandler.
	Errors func(*Errors)

	IPResolver IPResolver
	// Files backs File and Download when non-nil.
	Files fs.FS
	// Renderer renders named templates for Render.
	Renderer Renderer
}

// DefaultConfig returns the default request-processing settings.
func DefaultConfig() Config {
	return Config{
		BodyTimeout: 60 * time.Second,
		Limits: Limits{
			Body:    8 << 20,
			Uploads: 64 << 20,
			Fields:  1000,
			Files:   20,
		},
		MultipartMemory:           4 << 20,
		DisallowUnknownJSONFields: true,
	}
}

// settings is the immutable request-processing configuration resolved from Config.
type settings struct {
	timeout                   time.Duration
	bodyTimeout               time.Duration
	limits                    Limits
	multipartMemory           int64
	disallowUnknownJSONFields bool
	ipResolver                IPResolver
	accessLog                 AccessLog
	skipPaths                 map[string]struct{}
}

// records reports whether the access log keeps a request for path.
func (s *settings) records(path string) bool {
	if !s.accessLog.Enabled {
		return false
	}

	_, skip := s.skipPaths[path]
	return !skip
}

// deps holds the shared runtime dependencies a Mux passes to every request. It is
// built once at construction and read-only while serving, except for business,
// which the application fills in before serving through Mux.SetBusiness.
type deps struct {
	renderer Renderer
	files    fs.FS
	business any
	settings settings
}

// newDeps resolves defaults and copies configuration and runtime dependencies
// into their single runtime owner.
func newDeps(config Config, options Options) *deps {
	skipPaths := make(map[string]struct{}, len(config.AccessLog.SkipPaths))
	for _, path := range config.AccessLog.SkipPaths {
		skipPaths[path] = struct{}{}
	}

	return &deps{
		renderer: options.Renderer,
		files:    options.Files,
		settings: settings{
			timeout:                   config.Timeout,
			bodyTimeout:               config.BodyTimeout,
			limits:                    config.Limits,
			multipartMemory:           config.MultipartMemory,
			disallowUnknownJSONFields: config.DisallowUnknownJSONFields,
			ipResolver:                options.IPResolver,
			accessLog:                 config.AccessLog,
			skipPaths:                 skipPaths,
		},
	}
}
