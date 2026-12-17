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

func newApp() *luna.App {
	app := luna.New(luna.Options{
		Errors: func(errors *rest.Errors) {
			errors.Map(user.ErrNotFound, http.StatusNotFound)
			errors.Map(user.ErrDuplicate, http.StatusConflict)
		},
	})
	users := map[string]user.User{}

	app.Get("/health", func(c *rest.Context) error {
		return c.Text("ok")
	})

	app.Get("/users/{id}", func(c *rest.Context) error {
		found, ok := users[c.Req.Param("id")]
		if !ok {
			return user.ErrNotFound
		}
		return c.JSON(found)
	})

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

	app.Get("/search", func(c *rest.Context) error {
		filter, err := c.Req.BindQuery[struct {
			Page int `query:"page"`
		}]()
		if err != nil {
			return err
		}
		return c.JSON(map[string]int{"page": filter.Page})
	})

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

	app.Prefix("/v1").Group(routes.V1)

	return app
}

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
