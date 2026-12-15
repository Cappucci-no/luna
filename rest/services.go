package rest

import (
	"io/fs"
	"log/slog"
)

// settings is the immutable request-processing configuration resolved from Config.
type settings struct {
	maxBodyBytes              int64
	multipartMemory           int64
	disallowUnknownJSONFields bool
	ipResolver                IPResolver
}

// Services holds the shared runtime dependencies a Mux passes to every request.
// It is built once at construction and read-only while serving.
type Services struct {
	logger   *slog.Logger
	renderer Renderer
	files    fs.FS
	settings settings
}

// newServices resolves defaults and copies configuration and runtime
// dependencies into their single runtime owner.
func newServices(config Config, options Options) *Services {
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Services{
		logger:   logger,
		renderer: options.Renderer,
		files:    options.Files,
		settings: settings{
			maxBodyBytes:              config.MaxBodyBytes,
			multipartMemory:           config.MultipartMemory,
			disallowUnknownJSONFields: config.DisallowUnknownJSONFields,
			ipResolver:                options.IPResolver,
		},
	}
}
