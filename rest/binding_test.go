package rest_test

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

// pass sends request through a fresh standard handler and records the reply, for
// cases that need headers, cookies, or a path parameter.
func pass(t *testing.T, mux *rest.Mux, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	response := httptest.NewRecorder()
	serveStandard(t, mux).ServeHTTP(response, request)

	return response
}

func TestBodyBindingBoundaries(t *testing.T) {
	for _, test := range []struct {
		name, contentType, body string
		limit                   int64
		status                  int
	}{
		{"json", "application/json", `{"name":"Luna"}`, 1024, http.StatusOK},
		{"vendor json", "application/problem+json", `{"name":"Luna"}`, 1024, http.StatusOK},
		{"empty", "application/json", "", 1024, http.StatusBadRequest},
		{"unknown field", "application/json", `{"extra":true}`, 1024, http.StatusBadRequest},
		{"second json", "application/json", `{} {}`, 1024, http.StatusBadRequest},
		{"bad type", "application/json", `{"name":12}`, 1024, http.StatusBadRequest},
		{"oversized json", "application/json", `{"name":"Luna"}`, 8, http.StatusRequestEntityTooLarge},
		{"xml", "application/xml", `<user><name>Luna</name></user>`, 1024, http.StatusOK},
		{"vendor xml", "application/problem+xml", `<user><name>Luna</name></user>`, 1024, http.StatusOK},
		{"second xml", "application/xml", `<user/><user/>`, 1024, http.StatusBadRequest},
		{"form", "application/x-www-form-urlencoded", `name=Luna`, 1024, http.StatusOK},
		{"form with charset", "application/x-www-form-urlencoded; charset=utf-8", `name=Luna`, 1024, http.StatusOK},
		{"multipart", "multipart/form-data; boundary=luna", "--luna\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\nLuna\r\n--luna--\r\n", 1024, http.StatusOK},
		{"missing multipart boundary", "multipart/form-data", "invalid", 1024, http.StatusBadRequest},
		{"oversized form", "application/x-www-form-urlencoded", `name=Luna`, 4, http.StatusRequestEntityTooLarge},
		{"oversized multipart", "multipart/form-data; boundary=luna", "--luna\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\nLuna\r\n--luna--\r\n", 4, http.StatusRequestEntityTooLarge},
		{"bad form", "application/x-www-form-urlencoded", `name=%zz`, 1024, http.StatusBadRequest},
		{"unsupported", "text/plain", "Luna", 1024, http.StatusUnsupportedMediaType},
		{"missing content type", "", "Luna", 1024, http.StatusUnsupportedMediaType},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux(rest.Options{Config: func(c *rest.Config) { c.Limits.Body = test.limit }})
			mux.Post("/", func(c *rest.Context) error {
				var input struct {
					Name string `json:"name" xml:"name" form:"name"`
				}
				if err := c.Req.BindInto(&input); err != nil {
					return err
				}

				return c.Text(input.Name)
			})
			response := serve(serveStandard(t, mux), "POST", "/", test.contentType, test.body)
			if response.Code != test.status {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}

			if test.status == http.StatusOK && response.Body.String() != "Luna" {
				t.Fatal(response.Body.String())
			}
		})
	}
}

func TestBindFormRejectsOtherContentTypes(t *testing.T) {
	for _, test := range []struct{ name, contentType, body string }{
		{"json", "application/json", `{"name":"Luna"}`},
		{"xml", "application/xml", `<user><name>Luna</name></user>`},
		{"text", "text/plain", "name=Luna"},
		{"missing", "", "name=Luna"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Post("/into", func(c *rest.Context) error {
				var input struct {
					Name string `form:"name"`
				}
				if err := c.Req.BindFormInto(&input); err != nil {
					return err
				}

				return c.Text(input.Name)
			})
			mux.Post("/generic", func(c *rest.Context) error {
				input, err := c.Req.BindForm[struct {
					Name string `form:"name"`
				}]()
				if err != nil {
					return err
				}

				return c.Text(input.Name)
			})

			handler := serveStandard(t, mux)
			for _, path := range []string{"/into", "/generic"} {
				response := serve(handler, "POST", path, test.contentType, test.body)
				if response.Code != http.StatusUnsupportedMediaType {
					t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
				}
			}
		})
	}
}

func TestTextBindingSourcesAndConversions(t *testing.T) {
	mux := newMux()
	mux.Post("/users/{id}", func(c *rest.Context) error {
		var input struct {
			ID     int      `path:"id"`
			Tags   []string `query:"tag"`
			Active *bool    `query:"active"`
			Name   string   `form:"name"`
			Agent  string   `header:"X-Agent"`
			Theme  string   `cookie:"theme"`
		}
		for _, bind := range []func(any) error{
			c.Req.BindPathInto, c.Req.BindQueryInto, c.Req.BindFormInto,
			c.Req.BindHeaderInto, c.Req.BindCookieInto,
		} {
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

	request := httptest.NewRequest("POST", "/users/42?tag=go&tag=http&active=false&name=query",
		strings.NewReader("name=body"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Agent", "test")
	request.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})

	if response := pass(t, mux, request); response.Code != http.StatusNoContent {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestBindingDistinguishesInputAndProgrammingErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		target string
		bind   func(*rest.Request) error
		status int
	}{
		{"overflow", "/?n=9999", func(r *rest.Request) error {
			var input struct {
				N int8 `query:"n"`
			}

			return r.BindQueryInto(&input)
		}, http.StatusBadRequest},
		{"non-finite", "/?n=NaN", func(r *rest.Request) error {
			var input struct {
				N float64 `query:"n"`
			}

			return r.BindQueryInto(&input)
		}, http.StatusBadRequest},
		{"bad encoding", "/?n=%zz", func(r *rest.Request) error {
			var input struct {
				N int `query:"n"`
			}

			return r.BindQueryInto(&input)
		}, http.StatusBadRequest},
		{"invalid JSON target", "/", func(r *rest.Request) error {
			return r.BindJSONInto(42)
		}, http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Post("/", func(c *rest.Context) error { return test.bind(&c.Req) })
			response := serve(serveStandard(t, mux), "POST", test.target, "application/json", "{}")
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
		{"vendor xml", "application/problem+xml", `<user><name>Luna</name></user>`},
		{"form", "application/x-www-form-urlencoded", `name=Luna`},
		{"multipart", "multipart/form-data; boundary=luna", "--luna\r\nContent-Disposition: form-data; name=\"name\"\r\n\r\nLuna\r\n--luna--\r\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			mux := newMux()
			mux.Post("/", func(c *rest.Context) error {
				input, err := c.Req.Bind[genericUser]()
				if err != nil {
					return err
				}

				return c.JSON(input)
			})
			response := serve(serveStandard(t, mux), "POST", "/", test.contentType, test.body)
			if response.Code != http.StatusOK || response.Body.String() != `{"name":"Luna"}` {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestGenericBindReturnsZeroValueOnError(t *testing.T) {
	mux := newMux()
	var got genericUser
	mux.Post("/", func(c *rest.Context) error {
		input, err := c.Req.BindJSON[genericUser]()
		got = input
		if err == nil {
			t.Fatal("expected a binding error")
		}

		return err
	})

	response := serve(serveStandard(t, mux), "POST", "/", "application/json", `{"name":12}`)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status: %d", response.Code)
	}

	if !reflect.DeepEqual(got, genericUser{}) {
		t.Fatalf("error must return the zero value, got %+v", got)
	}
}

func TestGenericBindReturnsZeroValueAfterPartialBinding(t *testing.T) {
	type query struct {
		Name string `query:"name"`
		Port int    `query:"port"`
	}

	mux := newMux()
	var got query
	mux.Get("/", func(c *rest.Context) error {
		input, err := c.Req.BindQuery[query]()
		got = input
		if err == nil {
			t.Fatal("expected a binding error")
		}

		return err
	})

	if response := pass(t, mux, httptest.NewRequest("GET", "/?name=Luna&port=bad", nil)); response.Code != http.StatusBadRequest {
		t.Fatalf("status: %d", response.Code)
	}

	if !reflect.DeepEqual(got, query{}) {
		t.Fatalf("error must discard fields bound before the failure, got %+v", got)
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
			mux := newMux(rest.Options{Config: func(c *rest.Config) { c.Limits.Body = test.limit }})
			mux.Post("/", func(c *rest.Context) error {
				_, err := c.Req.BindJSON[genericUser]()

				return err
			})
			response := serve(serveStandard(t, mux), "POST", "/", "application/json", test.body)
			if response.Code != test.status {
				t.Fatalf("status: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestGenericBindTextSources(t *testing.T) {
	mux := newMux()
	mux.Get("/users/{id}", func(c *rest.Context) error {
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
			t.Fatalf("bound value: %+v %+v %+v %+v", path, query, header, cookie)
		}

		return c.NoContent()
	})

	request := httptest.NewRequest("GET", "/users/42?tag=go&tag=http&active=false", nil)
	request.Header.Set("X-Agent", "test")
	request.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})

	if response := pass(t, mux, request); response.Code != http.StatusNoContent {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

func TestBindIntoMatchesGeneric(t *testing.T) {
	// Both forms must use one binding handler and produce the same result.
	mux := newMux()
	mux.Post("/into", func(c *rest.Context) error {
		var input genericUser
		if err := c.Req.BindJSONInto(&input); err != nil {
			return err
		}

		return c.JSON(input)
	})
	mux.Post("/generic", func(c *rest.Context) error {
		input, err := c.Req.BindJSON[genericUser]()
		if err != nil {
			return err
		}

		return c.JSON(input)
	})

	handler := serveStandard(t, mux)
	for _, path := range []string{"/into", "/generic"} {
		response := serve(handler, "POST", path, "application/json", `{"name":"Luna"}`)
		if response.Code != http.StatusOK || response.Body.String() != `{"name":"Luna"}` {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body.String())
		}
	}
}

func TestBindIntoKeepsExistingValues(t *testing.T) {
	// BindInto targets an existing object, so prefilled defaults survive fields
	// the request omits. The generic form allocates a fresh zero value.
	mux := newMux()
	mux.Post("/", func(c *rest.Context) error {
		input := genericUser{Name: "default"}
		if err := c.Req.BindQueryInto(&input); err != nil {
			return err
		}

		if input.Name != "default" {
			t.Fatalf("prefilled value lost: %+v", input)
		}

		return c.Text(input.Name)
	})

	if response := pass(t, mux, httptest.NewRequest("POST", "/", strings.NewReader(""))); response.Code != http.StatusOK {
		t.Fatalf("status: %d %s", response.Code, response.Body.String())
	}
}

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

	handler := serveStandard(t, mux)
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
			response := serve(handler, "POST", test.path, "application/json", test.body)
			if response.Code != test.status {
				t.Fatalf("response: %d %s", response.Code, response.Body.String())
			}
		})
	}
}
