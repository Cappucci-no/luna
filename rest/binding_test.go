package rest

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestBodyBindingBoundaries(t *testing.T) {
	for _, test := range []struct {
		name, contentType, body string
		limit                   int64
		status                  int
	}{
		{"json", "application/json", `{"name":"Luna"}`, 1024, 200},
		{"vendor json", "application/problem+json", `{"name":"Luna"}`, 1024, 200},
		{"empty", "application/json", "", 1024, 400},
		{"unknown field", "application/json", `{"extra":true}`, 1024, 400},
		{"second json", "application/json", `{} {}`, 1024, 400},
		{"bad type", "application/json", `{"name":12}`, 1024, 400},
		{"oversized json", "application/json", `{"name":"Luna"}`, 8, 413},
		{"xml", "application/xml", `<user><name>Luna</name></user>`, 1024, 200},
		{"second xml", "application/xml", `<user/><user/>`, 1024, 400},
		{"form", "application/x-www-form-urlencoded", `name=Luna`, 1024, 200},
		{"form with charset", "application/x-www-form-urlencoded; charset=utf-8", `name=Luna`, 1024, 200},
		{"multipart", "multipart/form-data; boundary=luna", "--luna\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\nLuna\r\n--luna--\r\n", 1024, 200},
		{"missing multipart boundary", "multipart/form-data", "invalid", 1024, 400},
		{"oversized form", "application/x-www-form-urlencoded", `name=Luna`, 4, 413},
		{"bad form", "application/x-www-form-urlencoded", `name=%zz`, 1024, 400},
		{"unsupported", "text/plain", "Luna", 1024, 415},
		{"missing content type", "", "Luna", 1024, 415},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := testOptions()
			options.Configure = func(c *Config) { c.MaxBodyBytes = test.limit }
			router := New(options)
			router.Post("/", func(c *Context) error {
				var input struct {
					Name string `json:"name" xml:"name" form:"name"`
				}
				if err := c.Req.BindInto(&input); err != nil {
					return err
				}
				return c.Text(input.Name)
			})
			response := perform(router, "POST", "/", test.contentType, test.body)
			if response.Code != test.status {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
			if test.status == 200 && response.Body.String() != "Luna" {
				t.Fatal(response.Body.String())
			}
		})
	}
}

func TestTextBindingSourcesAndConversions(t *testing.T) {
	router := New(testOptions())
	router.Post("/users/{id}", func(c *Context) error {
		var input struct {
			ID     int      `path:"id"`
			Tags   []string `query:"tag"`
			Active *bool    `query:"active"`
			Name   string   `form:"name"`
			Agent  string   `header:"X-Agent"`
			Theme  string   `cookie:"theme"`
		}
		for _, bind := range []func(any) error{c.Req.BindPathInto, c.Req.BindQueryInto, c.Req.BindFormInto, c.Req.BindHeaderInto, c.Req.BindCookieInto} {
			if err := bind(&input); err != nil {
				return err
			}
		}
		if input.ID != 42 || !reflect.DeepEqual(input.Tags, []string{"go", "http"}) ||
			input.Active == nil || *input.Active || input.Name != "body" ||
			input.Agent != "test" || input.Theme != "dark" {
			t.Fatalf("bound value: %+v", input)
		}
		return c.NoContent()
	})
	request := httptest.NewRequest("POST", "/users/42?tag=go&tag=http&active=false&name=query", strings.NewReader("name=body"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Agent", "test")
	request.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != 204 {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestBindingDistinguishesInputAndProgrammingErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		target string
		bind   func(*Request) error
		status int
	}{
		{"overflow", "/?n=9999", func(r *Request) error {
			var input struct {
				N int8 `query:"n"`
			}
			return r.BindQueryInto(&input)
		}, 400},
		{"non-finite", "/?n=NaN", func(r *Request) error {
			var input struct {
				N float64 `query:"n"`
			}
			return r.BindQueryInto(&input)
		}, 400},
		{"bad encoding", "/?n=%zz", func(r *Request) error {
			var input struct {
				N int `query:"n"`
			}
			return r.BindQueryInto(&input)
		}, 400},
		{"unsupported field", "/?n=x", func(r *Request) error {
			var input struct {
				N map[string]string `query:"n"`
			}
			return r.BindQueryInto(&input)
		}, 500},
		{"invalid JSON target", "/", func(r *Request) error {
			return r.BindJSONInto(42)
		}, 500},
	} {
		t.Run(test.name, func(t *testing.T) {
			router := New(testOptions())
			router.Post("/", func(c *Context) error { return test.bind(&c.Req) })
			response := perform(router, "POST", test.target, "application/json", "{}")
			if response.Code != test.status {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

// genericUser binds from every tagged source so the generic Bind methods can be
// exercised against each Content-Type and text source.
type genericUser struct {
	Name string `json:"name" xml:"name" form:"name" query:"name"`
}

func TestGenericBindBodyByContentType(t *testing.T) {
	for _, test := range []struct{ name, contentType, body string }{
		{"json", "application/json", `{"name":"Luna"}`},
		{"vendor json", "application/problem+json", `{"name":"Luna"}`},
		{"xml", "application/xml", `<user><name>Luna</name></user>`},
		{"form", "application/x-www-form-urlencoded", `name=Luna`},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := New(testOptions())
			app.Post("/", func(c *Context) error {
				input, err := c.Req.Bind[genericUser]()
				if err != nil {
					return err
				}
				return c.JSON(input)
			})
			response := perform(app, "POST", "/", test.contentType, test.body)
			if response.Code != 200 || response.Body.String() != `{"name":"Luna"}` {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestGenericBindReturnsZeroValueOnError(t *testing.T) {
	app := New(testOptions())
	var got genericUser
	app.Post("/", func(c *Context) error {
		input, err := c.Req.BindJSON[genericUser]()
		got = input
		if err == nil {
			t.Fatal("expected a binding error")
		}
		return err
	})
	response := perform(app, "POST", "/", "application/json", `{"name":12}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status: %d", response.Code)
	}
	if !reflect.DeepEqual(got, genericUser{}) {
		t.Fatalf("error must return the zero value, got %+v", got)
	}
}

func TestGenericBindKeepsStatusMapping(t *testing.T) {
	for _, test := range []struct {
		name, body string
		limit      int64
		status     int
	}{
		{"malformed", `{`, 1024, http.StatusBadRequest},
		{"oversized", `{"name":"Luna"}`, 4, http.StatusRequestEntityTooLarge},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := testOptions()
			options.Configure = func(c *Config) { c.MaxBodyBytes = test.limit }
			app := New(options)
			app.Post("/", func(c *Context) error {
				_, err := c.Req.BindJSON[genericUser]()
				return err
			})
			response := perform(app, "POST", "/", "application/json", test.body)
			if response.Code != test.status {
				t.Fatalf("status: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestGenericBindTextSources(t *testing.T) {
	app := New(testOptions())
	type input struct {
		ID     int      `path:"id"`
		Tags   []string `query:"tag"`
		Active *bool    `query:"active"`
		Agent  string   `header:"X-Agent"`
		Theme  string   `cookie:"theme"`
	}
	app.Get("/users/{id}", func(c *Context) error {
		path, err := c.Req.BindPath[struct {
			ID int `path:"id"`
		}]()
		if err != nil {
			return err
		}
		query, err := c.Req.BindQuery[struct {
			Tags   []string `query:"tag"`
			Active *bool    `query:"active"`
		}]()
		if err != nil {
			return err
		}
		header, err := c.Req.BindHeader[struct {
			Agent string `header:"X-Agent"`
		}]()
		if err != nil {
			return err
		}
		cookie, err := c.Req.BindCookie[struct {
			Theme string `cookie:"theme"`
		}]()
		if err != nil {
			return err
		}
		if path.ID != 42 || !reflect.DeepEqual(query.Tags, []string{"go", "http"}) ||
			query.Active == nil || *query.Active || header.Agent != "test" || cookie.Theme != "dark" {
			combined := input{path.ID, query.Tags, query.Active, header.Agent, cookie.Theme}
			t.Fatalf("bound value: %+v", combined)
		}
		return c.NoContent()
	})
	request := httptest.NewRequest("GET", "/users/42?tag=go&tag=http&active=false", nil)
	request.Header.Set("X-Agent", "test")
	request.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	response := httptest.NewRecorder()
	app.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestBindIntoMatchesGeneric(t *testing.T) {
	// Both forms must use one binding engine and produce the same result.
	app := New(testOptions())
	app.Post("/into", func(c *Context) error {
		var input genericUser
		if err := c.Req.BindJSONInto(&input); err != nil {
			return err
		}
		return c.JSON(input)
	})
	app.Post("/generic", func(c *Context) error {
		input, err := c.Req.BindJSON[genericUser]()
		if err != nil {
			return err
		}
		return c.JSON(input)
	})
	for _, path := range []string{"/into", "/generic"} {
		response := perform(app, "POST", path, "application/json", `{"name":"Luna"}`)
		if response.Code != 200 || response.Body.String() != `{"name":"Luna"}` {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
	}
}

func TestBindIntoKeepsExistingValues(t *testing.T) {
	// BindInto targets an existing object, so prefilled defaults survive fields
	// the request omits. The generic form allocates a fresh zero value.
	app := New(testOptions())
	app.Post("/", func(c *Context) error {
		input := genericUser{Name: "default"}
		if err := c.Req.BindQueryInto(&input); err != nil {
			return err
		}
		if input.Name != "default" {
			t.Fatalf("prefilled value lost: %+v", input)
		}
		return c.Text(input.Name)
	})
	response := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/", strings.NewReader(""))
	app.ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("status: %d", response.Code)
	}
}
