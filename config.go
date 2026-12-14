package luna

import "time"

// ApplicationConfig contains serializable server and lifecycle settings.
// A supplied value is used as-is, including zero-valued HTTP timeouts.
type ApplicationConfig struct {
	Addr              string        `yaml:"addr"`
	ReadTimeout       time.Duration `yaml:"read_timeout"`
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	WriteTimeout      time.Duration `yaml:"write_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
	MaxHeaderBytes    int           `yaml:"max_header_bytes"`
	// ShutdownTimeout limits automatic draining. Non-positive values do not wait.
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

func DefaultApplicationConfig() ApplicationConfig {
	return ApplicationConfig{
		Addr:              ":8080",
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       time.Minute,
		ShutdownTimeout:   10 * time.Second,
	}
}
