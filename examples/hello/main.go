package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Cappucci-no/luna"
	"github.com/Cappucci-no/luna/config/env"
	"github.com/Cappucci-no/luna/examples/hello/routes"
	"github.com/Cappucci-no/luna/examples/hello/user"
	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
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
		Rest:      restEngine(),
	}
}

func restEngine() *rest.Engine {
	engine := rest.New(rest.Options{
		Middleware: []rest.Middleware{
			middleware.RequestID(),
			middleware.Logger(middleware.LoggerConfig{}),
			middleware.Recovery(middleware.RecoveryConfig{}),
			middleware.Errors(func(e *rest.Errors) {
				e.Map(user.ErrNotFound, http.StatusNotFound)
				e.Map(user.ErrDuplicate, http.StatusConflict)
			}),
			middleware.Timeout(env.Duration("REST_TIMEOUT", 5*time.Second)),
			middleware.BodyLimit(env.Int64("REST_MAX_BODY_BYTES", 10<<20)),
		},
	})
	routes.Register(engine.Router, new(user.Store))

	return engine
}
