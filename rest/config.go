package rest

import (
	"io/fs"
	"log/slog"
)

// Config holds serializable request-processing settings.
type Config struct {
	// MaxBodyBytes limits request bodies when positive. Zero disables it.
	MaxBodyBytes int64 `yaml:"max_body_bytes"`
	// MultipartMemory is the memory threshold for multipart file parts.
	MultipartMemory int64 `yaml:"multipart_memory"`
	// DisallowUnknownJSONFields rejects input fields absent from the target.
	DisallowUnknownJSONFields bool `yaml:"disallow_unknown_json_fields"`
}

// IPResolver maps a request's remote address to a client address. Forwarded
// headers must be trusted here.
type IPResolver func(remoteAddr string) string

// Options configures a Mux at construction. Config carries serializable request
// settings; the remaining fields supply runtime dependencies and behavior.
type Options struct {
	Config       func(*Config)
	Engine       func() (Engine, error)
	Middleware   func(*Chain)
	ErrorHandler ErrorHandler

	IPResolver IPResolver
	// Files backs File and Download when non-nil.
	Files fs.FS
	// Renderer renders named templates for Render.
	Renderer Renderer
	// Logger records request errors. Nil uses slog.Default.
	Logger *slog.Logger
}

// DefaultConfig returns the default request-processing settings.
func DefaultConfig() Config {
	return Config{
		MaxBodyBytes:              2 << 20,
		MultipartMemory:           1 << 20,
		DisallowUnknownJSONFields: true,
	}
}
