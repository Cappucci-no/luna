package rest_test

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/Cappucci-no/luna/rest"
)

// TestFormBindingReadsUploads keeps the form tag authoritative and fills
// *Upload fields from multipart parts, falling back to the json tag.
func TestFormBindingReadsUploads(t *testing.T) {
	mux := newMux()
	type uploadForm struct {
		Title  string         `form:"title"`
		Avatar *rest.Upload   `form:"avatar"`
		Files  []*rest.Upload `json:"files"`
	}
	mux.Post("/", func(c *rest.Context) error {
		var form uploadForm
		if err := c.Req.BindFormInto(&form); err != nil {
			return err
		}

		if form.Avatar == nil || form.Avatar.Name() != "a.png" ||
			len(form.Files) != 1 || form.Files[0].Name() != "b.txt" {
			t.Fatalf("uploads: %+v", form)
		}

		return c.JSON(map[string]string{"title": form.Title, "avatar": form.Avatar.Name()})
	})

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	if err := writer.WriteField("title", "Luna"); err != nil {
		t.Fatal(err)
	}

	if part, err := writer.CreateFormFile("avatar", "a.png"); err != nil {
		t.Fatal(err)
	} else if _, err := part.Write([]byte("png")); err != nil {
		t.Fatal(err)
	}

	if part, err := writer.CreateFormFile("files", "b.txt"); err != nil {
		t.Fatal(err)
	} else if _, err := part.Write([]byte("txt")); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest("POST", "/", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := pass(t, mux, request)
	if response.Code != http.StatusOK || response.Body.String() != `{"avatar":"a.png","title":"Luna"}` {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}
}

// TestUploadDetectsTypeFromBytes proves Upload ignores the client filename and
// Content-Type header when reporting the media type.
func TestUploadDetectsTypeFromBytes(t *testing.T) {
	mux := newMux()
	mux.Post("/", func(c *rest.Context) error {
		var form struct {
			Avatar *rest.Upload `form:"avatar"`
		}
		if err := c.Req.BindFormInto(&form); err != nil {
			return err
		}
		if form.Avatar == nil {
			return errors.New("upload is missing")
		}

		return c.JSON(map[string]any{
			"contentType": form.Avatar.ContentType(),
			"extension":   form.Avatar.Extension(),
			"name":        form.Avatar.Name(),
			"size":        form.Avatar.Size(),
		})
	})

	// A PNG signature is enough for http.DetectContentType, and the misleading
	// filename proves detection does not trust the client.
	data := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("avatar", "picture.dat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest("POST", "/", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := pass(t, mux, request)
	want := `{"contentType":"image/png","extension":"png","name":"picture.dat","size":16}`
	if response.Code != http.StatusOK || response.Body.String() != want {
		t.Fatalf("response: %d %s, want %s", response.Code, response.Body.String(), want)
	}
}

// TestMultipartTempFilesRemovedAfterRequest proves the request owns the parsed
// multipart form: a part above MultipartMemory spills to disk and is gone once the
// response is final, so a long-lived process never accumulates upload files.
func TestMultipartTempFilesRemovedAfterRequest(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("TMPDIR", directory)

	mux := newMux(rest.Options{Config: func(c *rest.Config) {
		c.Limits.Body = 1 << 20
		c.MultipartMemory = 1
	}})

	var spilled int
	mux.Post("/upload", func(c *rest.Context) error {
		if _, _, err := c.Req.FormFile("avatar"); err != nil {
			return err
		}

		entries, err := os.ReadDir(directory)
		if err != nil {
			return err
		}
		spilled = len(entries)

		return c.NoContent()
	})

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("avatar", "picture.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte("x"), 1<<10)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest("POST", "/upload", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if response := pass(t, mux, request); response.Code != http.StatusNoContent {
		t.Fatalf("response: %d %s", response.Code, response.Body.String())
	}

	if spilled == 0 {
		t.Fatal("upload stayed in memory; the memory threshold was not applied")
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("temporary files remain: %v", entries)
	}
}
