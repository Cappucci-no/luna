package fast

import (
	"errors"
	"time"
)

// Config holds fasthttp transport settings. Read and write timeouts bound
// socket I/O; IdleTimeout bounds keep-alive waits; ReadBufferSize bounds the
// per-request read buffer.
type Config struct {
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
	IdleTimeout    time.Duration
	ReadBufferSize int
}

// DefaultConfig returns the transport defaults used by NewEngine.
func DefaultConfig() Config {
	return Config{
		ReadTimeout:    30 * time.Second,
		IdleTimeout:    time.Minute,
		ReadBufferSize: 4096,
	}
}

// validate rejects negative durations and buffer sizes.
func (c Config) validate() error {
	if c.ReadTimeout < 0 ||
		c.WriteTimeout < 0 ||
		c.IdleTimeout < 0 ||
		c.ReadBufferSize < 0 {
		return errors.New("fast: server timeouts and buffer sizes must not be negative")
	}

	return nil
}
