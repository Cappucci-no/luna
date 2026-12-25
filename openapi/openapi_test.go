package openapi

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Cappucci-no/luna/rest"
)

func TestRouter(t *testing.T) {
	tests := []struct {
		name   string
		router *rest.Router
	}{
		{"zero value", nil},
		{"with router", rest.NewRouter()},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := &Router{router: test.router}

			assert.Same(t, test.router, got.router)
		})
	}
}
