package main

import (
	"net/http"

	"github.com/Cappucci-no/luna"
	"github.com/Cappucci-no/luna/examples/hello/routes"
	"github.com/Cappucci-no/luna/examples/hello/user"
	"github.com/Cappucci-no/luna/rest"
)

func main() {
	luna.Main(options())
}

func options() luna.Options {
	return luna.Options{
		Configure: configure,
		Errors: func(e *rest.Errors) {
			e.Map(user.ErrNotFound, http.StatusNotFound)
			e.Map(user.ErrDuplicate, http.StatusConflict)
		},
		Routes: func(r *rest.Router) {
			routes.Register(r, new(user.Store))
		},
	}
}

func configure(c *luna.Config) {
	c.Server.Port = 8888
	c.Log.Format = "pretty"
	c.App.Env = "local"
	c.REST.RequestID = true
	c.REST.AccessLog = true
}
