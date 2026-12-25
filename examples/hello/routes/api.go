package routes

import (
	"net/http"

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

type avatarForm struct {
	Title  string       `json:"title" form:"title"`
	Avatar *rest.Upload `json:"avatar" form:"avatar"`
}

// Register binds the application's store to its HTTP handlers.
//
//	routes.Register(engine.Router, new(user.Store))
func Register(r *rest.Router, users *user.Store) {
	r.Get("/health", func(c *rest.Context) error {
		return c.Text("ok")
	})

	r.Get("/users/{id}", func(c *rest.Context) error {
		found, err := users.Find(c.Req.Param("id"))
		if err != nil {
			return err
		}

		return c.JSON(found)
	})

	r.Post("/users", func(c *rest.Context) error {
		input, err := c.Req.Validate[createUser]()
		if err != nil {
			return err
		}

		created, err := users.Create(input.Name, input.Email)
		if err != nil {
			return err
		}

		return c.JSON(created).Status(http.StatusCreated).Header("X-Created", "true")
	})

	r.Get("/search", func(c *rest.Context) error {
		filter, err := c.Req.BindQuery[struct {
			Page int `query:"page"`
		}]()
		if err != nil {
			return err
		}

		return c.JSON(map[string]int{"page": filter.Page})
	})

	r.Post("/avatar", func(c *rest.Context) error {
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

	r.Prefix("/v1").Group(V1)
}

func (u *createUser) Rules() validation.Rules {
	return validation.For(u,
		rule.Field(&u.Name, rule.Required, rule.Max(50)),
		rule.Field(&u.Email, rule.Required, rule.Email),
		rule.Field(&u.Password, rule.Required, rule.Password.Min(8).MixedCase().Numbers()),
		rule.Field(&u.Birthday, rule.Required, rule.Date, rule.BeforeToday),
		rule.Field(&u.Website, rule.URL),
		rule.Field(&u.Roles, rule.Each(rule.In("admin", "editor", "viewer"))),
		rule.Field(&u.Terms, rule.Accepted),
	)
}

func (f *avatarForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.Max(80)),
		rule.Field(&f.Avatar, rule.Required, rule.Image, rule.Mimes("png", "jpg")),
	)
}
