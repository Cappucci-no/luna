package native

import (
	"testing"
	"time"
)

func TestNewStandardAppliesConfig(t *testing.T) {
	engine, err := NewStandard(func(c *Config) {
		c.ReadTimeout = 3 * time.Second
		c.ReadHeaderTimeout = 2 * time.Second
		c.WriteTimeout = time.Minute
		c.IdleTimeout = 4 * time.Second
		c.MaxHeaderBytes = 4096
	})
	if err != nil {
		t.Fatal(err)
	}

	server := engine.server
	if server.ReadTimeout != 3*time.Second ||
		server.ReadHeaderTimeout != 2*time.Second ||
		server.WriteTimeout != time.Minute ||
		server.IdleTimeout != 4*time.Second ||
		server.MaxHeaderBytes != 4096 {
		t.Fatalf("server config was not applied: %+v", server)
	}
}

func TestNewStandardRejectsNegativeConfig(t *testing.T) {
	for name, configure := range map[string]func(*Config){
		"ReadTimeout":       func(c *Config) { c.ReadTimeout = -1 },
		"ReadHeaderTimeout": func(c *Config) { c.ReadHeaderTimeout = -1 },
		"WriteTimeout":      func(c *Config) { c.WriteTimeout = -1 },
		"IdleTimeout":       func(c *Config) { c.IdleTimeout = -1 },
		"MaxHeaderBytes":    func(c *Config) { c.MaxHeaderBytes = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewStandard(configure); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}
