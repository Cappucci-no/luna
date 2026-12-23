package main

import (
	"errors"
	"log"
	"net/http"
	"os"

	"github.com/Cappucci-no/luna"
	"github.com/Cappucci-no/luna/config/env"
	"github.com/Cappucci-no/luna/examples/hello/routes"
	"github.com/Cappucci-no/luna/examples/hello/user"
	"github.com/Cappucci-no/luna/rest"
)

func main() {
	if err := env.Load(".env"); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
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
