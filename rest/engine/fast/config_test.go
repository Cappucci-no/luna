package fast

import (
	"testing"
	"time"
)

func TestNewEngineAppliesConfig(t *testing.T) {
	engine, err := NewEngine(func(c *Config) {
		c.ReadTimeout = 3 * time.Second
		c.WriteTimeout = 4 * time.Second
		c.IdleTimeout = 5 * time.Second
		c.ReadBufferSize = 8192
	})
	if err != nil {
		t.Fatal(err)
	}

	if engine.srv.ReadTimeout != 3*time.Second ||
		engine.srv.WriteTimeout != 4*time.Second ||
		engine.srv.IdleTimeout != 5*time.Second ||
		engine.srv.ReadBufferSize != 8192 {
		t.Fatalf("server config: %+v", engine.srv)
	}
}

func TestNewEngineRejectsNegativeConfig(t *testing.T) {
	for name, configure := range map[string]func(*Config){
		"read timeout":     func(c *Config) { c.ReadTimeout = -time.Second },
		"write timeout":    func(c *Config) { c.WriteTimeout = -time.Second },
		"idle timeout":     func(c *Config) { c.IdleTimeout = -time.Second },
		"read buffer size": func(c *Config) { c.ReadBufferSize = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewEngine(configure); err == nil {
				t.Fatal("expected configuration error")
			}
		})
	}
}
