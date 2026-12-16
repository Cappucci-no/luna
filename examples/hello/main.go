// Command example is a Luna application that demonstrates request binding,
// validation, domain error mapping, routing groups, and the response API. It
// listens on :8080 and stores users in memory.
package main

import (
	"log"
	"net/http"
	"strconv"

	"github.com/Cappucci-no/luna"
	"github.com/Cappucci-no/luna/examples/hello/routes"
	"github.com/Cappucci-no/luna/examples/hello/user"
	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

// createUser is the request body for creating a user. Its Rules method binds
// validation rules to its fields; c.Req.Validate[createUser] binds and checks in
// one step.
type createUser struct {
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	Password string   `json:"password"`
	Birthday string   `json:"birthday"`
	Website  string   `json:"website"`
	Roles    []string `json:"roles"`
	Terms    bool     `json:"terms"`
}

func (f *createUser) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(50)),
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.Password, rule.Required, rule.Password.Min(8).MixedCase().Numbers()),
		rule.Field(&f.Birthday, rule.Required, rule.Date, rule.BeforeToday),
		rule.Field(&f.Website, rule.URL),
		rule.Field(&f.Roles, rule.Each(rule.In("admin", "editor", "viewer"))),
		rule.Field(&f.Terms, rule.Accepted),
	)
}

func main() {
	if err := newApp().Run(); err != nil {
		log.Fatal(err)
	}
}

// newApp assembles the application without starting a listener, so both the
// runnable example and its tests use the same routes and error mapping.
func newApp() *luna.App {
	app := luna.New(luna.Options{
		Errors: func(errors *rest.Errors) {
			errors.Map(user.ErrNotFound, http.StatusNotFound)
			errors.Map(user.ErrDuplicate, http.StatusConflict)
		},
	})
	users := map[string]user.User{}

	// A liveness probe that returns plain text.
	app.Get("/health", func(c *rest.Context) error {
		return c.Text("ok")
	})

	// Show reads a path parameter and returns JSON.
	app.Get("/users/{id}", func(c *rest.Context) error {
		found, ok := users[c.Req.Param("id")]
		if !ok {
			return user.ErrNotFound
		}
		return c.JSON(found)
	})

	// Store binds and validates the body. A validation failure returns
	// validation.Errors, which the default error handler renders as a 422 with
	// {"message": ..., "errors": {field: [messages]}}.
	app.Post("/users", func(c *rest.Context) error {
		input, err := c.Req.Validate[createUser]()
		if err != nil {
			return err
		}
		for _, existing := range users {
			if existing.Email == input.Email {
				return user.ErrDuplicate
			}
		}
		created := user.User{ID: strconv.Itoa(len(users) + 1), Name: input.Name, Email: input.Email}
		users[created.ID] = created
		return c.Status(http.StatusCreated).Header("X-Created", "true").JSON(created)
	})

	// Search demonstrates the generic BindQuery form: it returns the bound value
	// and reads query parameters only.
	app.Get("/search", func(c *rest.Context) error {
		filter, err := c.Req.BindQuery[struct {
			Page int `query:"page"`
		}]()
		if err != nil {
			return err
		}
		return c.JSON(map[string]int{"page": filter.Page})
	})

	// Upload accepts a multipart form with a text field and an image. An
	// *rest.Upload field is filled from the multipart parts, and the file rules
	// validate content type and size.
	app.Post("/avatar", func(c *rest.Context) error {
		form, err := c.Req.Validate[avatarForm]()
		if err != nil {
			return err
		}
		return c.JSON(map[string]any{
			"title":       form.Title,
			"filename":    form.Avatar.Name(),
			"size":        form.Avatar.Size(),
			"contentType": form.Avatar.ContentType(),
		})
	})

	// Register a grouped router scope.
	app.Prefix("/v1").Group(routes.V1)

	return app
}

// avatarForm is a multipart form with an uploaded image.
type avatarForm struct {
	Title  string       `json:"title" form:"title"`
	Avatar *rest.Upload `json:"avatar" form:"avatar"`
}

func (f *avatarForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.Max(80)),
		rule.Field(&f.Avatar, rule.Required, rule.Image, rule.Mimes("png", "jpg")),
	)
}
