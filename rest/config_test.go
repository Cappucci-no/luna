package rest

import "testing"

func TestOptionsConfiguration(t *testing.T) {
	for _, test := range []struct {
		name       string
		options    func() Options
		body       string
		wantStatus int
	}{
		{
			"logger only keeps strict JSON",
			func() Options { return Options{Logger: testOptions().Logger} },
			`{"unknown":true}`,
			400,
		},
		{
			"explicit false disables strict JSON",
			func() Options {
				cfg := DefaultConfig()
				cfg.DisallowUnknownJSONFields = false

				return Options{Configure: func(c *Config) { *c = cfg }}
			},
			`{"unknown":true}`,
			204,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := New(test.options())
			app.Post("/", func(c *Context) error {
				var input struct {
					Name string `json:"name"`
				}
				if err := c.Req.BindJSONInto(&input); err != nil {
					return err
				}

				return c.NoContent()
			})

			response := perform(app, "POST", "/", "application/json", test.body)
			if response.Code != test.wantStatus {
				t.Fatalf("status: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestOptionsRunOnlyDuringConstruction(t *testing.T) {
	var configured, assembled int
	app := New(Options{
		Configure: func(c *Config) {
			configured++
			if *c != DefaultConfig() {
				t.Fatal("Configure did not receive defaults")
			}

			c.MaxBodyBytes = 0
		},
		Middleware: func(chain *Chain) { assembled++ },
	})

	if configured != 1 || assembled != 1 || app.config.MaxBodyBytes != 0 {
		t.Fatal("unexpected initialization")
	}

	app.Get("/", func(c *Context) error { return c.NoContent() })
	for range 2 {
		perform(app, "GET", "/", "", "")
	}

	if configured != 1 || assembled != 1 {
		t.Fatal("configuration repeated during request")
	}
}
