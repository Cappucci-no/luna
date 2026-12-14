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

	// IPResolver maps a request's remote address to a client address. It is
	// optional and never serialized; forwarded headers must be trusted here.
	IPResolver func(remoteAddr string) string `yaml:"-"`
	// Files backs File and Download when non-nil.
	Files fs.FS `yaml:"-"`
	// Renderer renders named templates for Render.
	Renderer Renderer `yaml:"-"`
	// Logger records request errors. Nil uses slog.Default.
	Logger *slog.Logger `yaml:"-"`
}

// Options configures a Mux at construction.
type Options struct {
	Config func(*Config)
	// Factory builds the Engine on the first Engine call; the Mux then registers
	// every route on it, so an engine constructor takes no arguments. Nil makes
	// Engine report ErrNoEngine; luna supplies the standard engine by default.
	Factory      func() (Engine, error)
	Middleware   func(*Chain)
	ErrorHandler ErrorHandler
}

// DefaultConfig returns the default request-processing settings.
func DefaultConfig() Config {
	return Config{
		MaxBodyBytes:              2 << 20,
		MultipartMemory:           1 << 20,
		DisallowUnknownJSONFields: true,
	}
}
