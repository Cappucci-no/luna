package rest

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type validateUser struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func (f *validateUser) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(20)),
		rule.Field(&f.Email, rule.Required, rule.Email),
	)
}

func TestRequestValidate(t *testing.T) {
	for _, test := range []struct {
		name       string
		body       string
		wantStatus int
		wantBody   string
	}{
		{"valid", `{"name":"Ada","email":"ada@example.com"}`, http.StatusCreated, `{"name":"Ada","email":"ada@example.com"}`},
		{"invalid fields", `{"email":"not-an-email"}`, http.StatusUnprocessableEntity, ""},
		{"malformed JSON", `{`, http.StatusBadRequest, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := New(testOptions())
			app.Post("/users", func(c *Context) error {
				input, err := c.Req.Validate[validateUser]()
				if err != nil {
					return err
				}

				return c.Status(http.StatusCreated).JSON(input)
			})

			response := perform(app, "POST", "/users", "application/json", test.body)
			if response.Code != test.wantStatus {
				t.Fatalf("status: %d %s", response.Code, response.Body.String())
			}

			if test.wantBody != "" && response.Body.String() != test.wantBody {
				t.Fatalf("body: %s", response.Body.String())
			}
		})
	}
}

func TestRequestValidateErrorBody(t *testing.T) {
	app := New(testOptions())
	app.Post("/users", func(c *Context) error {
		input, err := c.Req.Validate[validateUser]()
		if err != nil {
			return err
		}

		return c.Status(http.StatusCreated).JSON(input)
	})

	response := perform(app, "POST", "/users", "application/json", `{"email":"not-an-email"}`)

	var body struct {
		Message string              `json:"message"`
		Errors  map[string][]string `json:"errors"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad JSON %s: %v", response.Body.String(), err)
	}

	if body.Message != "The given data was invalid." {
		t.Fatalf("message: %q", body.Message)
	}

	if len(body.Errors["name"]) == 0 || len(body.Errors["email"]) == 0 {
		t.Fatalf("errors: %v", body.Errors)
	}
}
