package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Cappucci-no/luna/rest"
)

func TestV1(t *testing.T) {
	tests := []struct {
		name       string
		register   func(*rest.Router)
		target     string
		wantStatus int
		wantBody   string
	}{
		{"versioned route", func(r *rest.Router) { r.Prefix("/v1").Group(V1) }, "/v1/one", http.StatusOK, "one"},
		{"temporary handler", func(r *rest.Router) { r.Get("/tmp", Tmp) }, "/tmp", http.StatusOK, "tmp"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := rest.New()
			test.register(engine.Router)
			req := httptest.NewRequest(http.MethodGet, test.target, nil)
			resp := httptest.NewRecorder()

			engine.ServeHTTP(resp, req)

			assert.Equal(t, test.wantStatus, resp.Code)
			assert.Equal(t, test.wantBody, resp.Body.String())
		})
	}
}
