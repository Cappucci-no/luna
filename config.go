package luna

import "time"

// Config contains the listening address and lifecycle settings of an App.
type Config struct {
	Addr string `yaml:"addr"`
	// ShutdownTimeout limits automatic draining. Non-positive values do not wait.
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

// DefaultConfig returns the default application settings.
func DefaultConfig() Config {
	return Config{
		Addr:            ":8080",
		ShutdownTimeout: 10 * time.Second,
	}
}
