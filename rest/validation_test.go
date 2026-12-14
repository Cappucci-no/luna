package rest_test

import (
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

func TestValidateGenericAndInto(t *testing.T) {
	mux := newMux()
	mux.Post("/generic", func(c *rest.Context) error {
		input, err := c.Req.Validate[createUser]()
		if err != nil {
			return err
		}

		return c.JSON(input)
	})
	mux.Post("/into", func(c *rest.Context) error {
		input := new(createUser)
		if err := c.Req.ValidateInto(input); err != nil {
			return err
		}

		return c.JSON(input)
	})

	engine := serveStandard(t, mux)
	for _, test := range []struct {
		name, path, body string
		status           int
	}{
		{"generic valid", "/generic", `{"name":"Ada","email":"ada@example.com"}`, http.StatusOK},
		{"into valid", "/into", `{"name":"Ada","email":"ada@example.com"}`, http.StatusOK},
		{"generic invalid", "/generic", `{"email":"bad"}`, http.StatusUnprocessableEntity},
		{"into invalid", "/into", `{"email":"bad"}`, http.StatusUnprocessableEntity},
		{"generic malformed", "/generic", `{"email":`, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := serve(engine, "POST", test.path, "application/json", test.body)
			if response.Code != test.status {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
		})
	}
}
