package rest

import (
	"io/fs"
	"log/slog"
)

// Services holds the shared runtime dependencies a Mux passes to every request.
// It is built once at construction and read-only while serving.
type Services struct {
	logger   *slog.Logger
	renderer Renderer
	files    fs.FS
	config   Config
}

// newServices resolves defaults for a Config handed to New.
func newServices(config Config) *Services {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Services{
		logger:   logger,
		renderer: config.Renderer,
		files:    config.Files,
		config:   config,
	}
}
