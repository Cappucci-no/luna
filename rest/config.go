package rest

import (
	"io/fs"
	"log/slog"
)

type (
	// Config contains serializable request-processing settings.
	Config struct {
		// MaxBodyBytes limits bodies when positive. Zero disables the limit.
		MaxBodyBytes int64 `yaml:"max_body_bytes"`
		// MultipartMemory is the memory threshold for multipart file parts.
		MultipartMemory int64 `yaml:"multipart_memory"`
		// DisallowUnknownJSONFields rejects input fields absent from the target.
		DisallowUnknownJSONFields bool `yaml:"disallow_unknown_json_fields"`
	}

	// Options configures a Kernel at construction. Both callbacks run only in New.
	Options struct {
		// Configure adjusts DefaultConfig, including explicit zero values.
		Configure func(*Config)
		// Middleware applies to all requests, including routing errors and redirects.
		Middleware func(*Chain)

		// Engine defaults to a fresh http.ServeMux.
		Engine       Engine
		ErrorHandler ErrorHandler
		Renderer     Renderer
		IPResolver   IPResolver
		// Files is used by File and Download. Nil selects http.ServeFile.
		Files  fs.FS
		Logger *slog.Logger
	}
)

// DefaultConfig returns the default request-processing settings.
func DefaultConfig() Config {
	return Config{
		MaxBodyBytes:              2 << 20,
		MultipartMemory:           1 << 20,
		DisallowUnknownJSONFields: true,
	}
}
