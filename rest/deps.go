package rest

import "io/fs"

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
