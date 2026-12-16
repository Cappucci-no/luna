package rest_test

import (
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

// TestDefaultConfigPinsRequestPolicy pins the defaults a Mux applies when the
// application configures nothing.
func TestDefaultConfigPinsRequestPolicy(t *testing.T) {
	config := rest.DefaultConfig()

	if config.MaxBodyBytes != 2<<20 {
		t.Fatalf("MaxBodyBytes = %d, want %d", config.MaxBodyBytes, int64(2<<20))
	}
	if config.MultipartMemory != 1<<20 {
		t.Fatalf("MultipartMemory = %d, want %d", config.MultipartMemory, int64(1<<20))
	}
	if !config.DisallowUnknownJSONFields {
		t.Fatal("unknown JSON fields must be rejected by default")
	}
	if config.AccessLog.Enabled {
		t.Fatal("the access log must be off by default")
	}
}

// TestOptionsConfigAppliesBodyLimit proves Options.Config reaches the engine: a
// body above the limit is rejected before a handler can decode it.
func TestOptionsConfigAppliesBodyLimit(t *testing.T) {
	mux := newMux(rest.Options{
		Config: func(config *rest.Config) { config.MaxBodyBytes = 4 },
	})
	mux.Post("/", func(c *rest.Context) error {
		var in struct {
			Name string `json:"name"`
		}
		if err := c.Req.BindJSONInto(&in); err != nil {
			return err
		}

		return c.Text(in.Name)
	})

	response := serve(serveStandard(t, mux), "POST", "/", "application/json", `{"name":"luna"}`)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusRequestEntityTooLarge, response.Body.String())
	}
}
