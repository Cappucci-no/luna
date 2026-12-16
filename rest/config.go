package rest

import (
	"io/fs"

	"github.com/Cappucci-no/luna/rest/engine"
)

// Config holds serializable request-processing settings.
type Config struct {
	// MaxBodyBytes limits request bodies when positive. Zero disables it.
	MaxBodyBytes int64 `yaml:"max_body_bytes"`
	// MultipartMemory is the memory threshold for multipart file parts.
	MultipartMemory int64 `yaml:"multipart_memory"`
	// DisallowUnknownJSONFields rejects input fields absent from the target.
	DisallowUnknownJSONFields bool `yaml:"disallow_unknown_json_fields"`
	// AccessLog records completed requests.
	AccessLog AccessLog `yaml:"access_log"`
}

// AccessLog records one line per request once its reply is final. It is request
// policy, so it belongs to Config: the REST core is the only layer that knows the
// status a request actually sent, including a status an ErrorHandler produced.
//
// The record carries the request context's attributes, so a request id added by
// middleware appears without this layer knowing the middleware. Requests the
// engine answers before reaching a route are not logged; register a route for them
// when they must appear.
type AccessLog struct {
	// Enabled records every completed request.
	Enabled bool `yaml:"enabled"`
	// SkipPaths are exact request paths left unrecorded, such as "/health".
	SkipPaths []string `yaml:"skip_paths"`
}

// IPResolver maps a request's remote address to a client address. Forwarded
// headers must be trusted here.
type IPResolver func(remoteAddr string) string

// Options configures a Mux at construction. Config carries serializable request
// settings; the remaining fields supply runtime dependencies and behavior.
type Options struct {
	Config       func(*Config)
	Engine       engine.Factory
	Middleware   func(*Chain)
	ErrorHandler ErrorHandler

	IPResolver IPResolver
	// Files backs File and Download when non-nil.
	Files fs.FS
	// Renderer renders named templates for Render.
	Renderer Renderer
}

// DefaultConfig returns the default request-processing settings.
func DefaultConfig() Config {
	return Config{
		MaxBodyBytes:              2 << 20,
		MultipartMemory:           1 << 20,
		DisallowUnknownJSONFields: true,
	}
}

// settings is the immutable request-processing configuration resolved from Config.
type settings struct {
	maxBodyBytes              int64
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
			maxBodyBytes:              config.MaxBodyBytes,
			multipartMemory:           config.MultipartMemory,
			disallowUnknownJSONFields: config.DisallowUnknownJSONFields,
			ipResolver:                options.IPResolver,
			accessLog:                 config.AccessLog,
			skipPaths:                 skipPaths,
		},
	}
}
