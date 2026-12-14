package rest

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type uploadForm struct {
	Title  string  `json:"title" form:"title"`
	Avatar *Upload `json:"avatar" form:"avatar"`
}

func (f *uploadForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required),
		rule.Field(&f.Avatar, rule.Required, rule.Image, rule.Mimes("png", "image/*")),
	)
}

// PNG magic bytes followed by padding make http.DetectContentType report PNG.
var pngBytes = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}

// multipartRequest builds a multipart request with one text field and one file.
func multipartRequest(t *testing.T, field, value, filename string, content []byte) *http.Request {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	if err := writer.WriteField(field, value); err != nil {
		t.Fatal(err)
	}

	part, err := writer.CreateFormFile("avatar", filename)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := part.Write(content); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest("POST", "/", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())

	return request
}

func TestUploadValidation(t *testing.T) {
	for _, test := range []struct {
		name       string
		filename   string
		content    []byte
		wantStatus int
		wantBody   string
	}{
		{
			"valid PNG",
			"pic.png",
			pngBytes,
			http.StatusOK,
			`{"contentType":"image/png","size":16,"title":"Hello"}`,
		},
		{
			"rejects text upload",
			"notes.txt",
			[]byte("just some plain text content here"),
			http.StatusUnprocessableEntity,
			"",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			app := New(testOptions())
			app.Post("/", func(c *Context) error {
				form, err := c.Req.Validate[uploadForm]()
				if err != nil {
					return err
				}

				return c.JSON(map[string]any{
					"title":       form.Title,
					"contentType": form.Avatar.ContentType(),
					"size":        form.Avatar.Size(),
				})
			})

			request := multipartRequest(t, "title", "Hello", test.filename, test.content)
			response := httptest.NewRecorder()
			app.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status: %d %s", response.Code, response.Body.String())
			}

			if test.wantBody != "" && response.Body.String() != test.wantBody {
				t.Fatalf("body: %s", response.Body.String())
			}

			if test.wantStatus == http.StatusUnprocessableEntity && !bytes.Contains(response.Body.Bytes(), []byte("avatar")) {
				t.Fatalf("expected avatar error: %s", response.Body.String())
			}
		})
	}
}
