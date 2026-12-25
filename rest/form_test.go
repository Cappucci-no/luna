package rest_test

import (
	"bytes"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/rest"
	"github.com/Cappucci-no/luna/rest/middleware"
)

type formPart struct {
	field    string
	filename string
	content  string
}

func formMultipartRequest(t *testing.T, parts ...formPart) *http.Request {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, part := range parts {
		if part.filename != "" {
			partWriter, err := writer.CreateFormFile(part.field, part.filename)
			require.NoError(t, err)
			_, err = partWriter.Write([]byte(part.content))
			require.NoError(t, err)
			continue
		}
		require.NoError(t, writer.WriteField(part.field, part.content))
	}
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func formReadUpload(upload *rest.Upload) ([]byte, error) {
	file, err := upload.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()

	return io.ReadAll(file)
}

func TestFormBindingReadsUploads(t *testing.T) {
	type uploadForm struct {
		Title  string         `form:"title"`
		Avatar *rest.Upload   `form:"avatar"`
		Files  []*rest.Upload `json:"files"`
	}
	tests := []struct {
		name           string
		bindInto       bool
		contentType    string
		body           string
		parts          []formPart
		wantTitle      string
		wantAvatarName string
		wantAvatarSize int64
		wantAvatarBody string
		wantFiles      []string
	}{
		{
			name: "multipart fields and uploads",
			parts: []formPart{
				{field: "title", content: "Luna"},
				{field: "avatar", filename: "a.png", content: "png-data"},
				{field: "files", filename: "b.txt", content: "txt"},
				{field: "files", filename: "c.txt", content: "more"},
			},
			wantTitle:      "Luna",
			wantAvatarName: "a.png",
			wantAvatarSize: 8,
			wantAvatarBody: "png-data",
			wantFiles:      []string{"b.txt", "c.txt"},
		},
		{
			name:     "BindInto reuses multipart media type",
			bindInto: true,
			parts: []formPart{
				{field: "title", content: "Form"},
				{field: "avatar", filename: "pic.jpg", content: "jpeg-data"},
				{field: "files", filename: "report.txt", content: "report"},
			},
			wantTitle:      "Form",
			wantAvatarName: "pic.jpg",
			wantAvatarSize: 9,
			wantAvatarBody: "jpeg-data",
			wantFiles:      []string{"report.txt"},
		},
		{
			name:        "urlencoded form binds first value without uploads",
			contentType: "application/x-www-form-urlencoded",
			body:        "title=Form&title=Ignored",
			wantTitle:   "Form",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine()
			var got struct {
				title      string
				avatarName string
				avatarSize int64
				avatarBody string
				files      []string
			}
			engine.Post("/", func(c *rest.Context) error {
				var form uploadForm
				var err error
				if test.bindInto {
					err = c.Req.BindInto(&form)
				} else {
					err = c.Req.BindFormInto(&form)
				}
				if err != nil {
					return err
				}

				got.title = form.Title
				if form.Avatar != nil {
					got.avatarName = form.Avatar.Name()
					got.avatarSize = form.Avatar.Size()
					data, err := formReadUpload(form.Avatar)
					if err != nil {
						return err
					}
					got.avatarBody = string(data)
				}
				for _, file := range form.Files {
					got.files = append(got.files, file.Name())
				}

				return c.NoContent()
			})

			var req *http.Request
			if len(test.parts) > 0 {
				req = formMultipartRequest(t, test.parts...)
			} else {
				req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := pass(t, engine, req)

			require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
			assert.Equal(t, test.wantTitle, got.title)
			assert.Equal(t, test.wantAvatarName, got.avatarName)
			assert.Equal(t, test.wantAvatarSize, got.avatarSize)
			assert.Equal(t, test.wantAvatarBody, got.avatarBody)
			assert.Equal(t, test.wantFiles, got.files)
		})
	}
}

func TestFormValue(t *testing.T) {
	tests := []struct {
		name        string
		target      string
		contentType string
		body        string
		parts       []formPart
		options     []rest.FormOptions
		want        string
	}{
		{
			name:        "first urlencoded body value ignores query and duplicates",
			target:      "/?name=query&ignored=1",
			contentType: "application/x-www-form-urlencoded",
			body:        "name=luna&name=second&age=3",
			options:     []rest.FormOptions{{MaxFields: 2}},
			want:        "luna",
		},
		{
			name:        "missing urlencoded value",
			contentType: "application/x-www-form-urlencoded",
			body:        "age=3",
			want:        "",
		},
		{
			name: "first multipart value",
			parts: []formPart{
				{field: "name", content: "luna"},
				{field: "name", content: "second"},
			},
			want: "luna",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine()
			var (
				got    string
				gotErr error
			)
			engine.Post("/", func(c *rest.Context) error {
				got, gotErr = c.Req.FormValue("name", test.options...)
				if gotErr != nil {
					return gotErr
				}
				return c.NoContent()
			})

			var req *http.Request
			if len(test.parts) > 0 {
				req = formMultipartRequest(t, test.parts...)
			} else {
				target := test.target
				if target == "" {
					target = "/"
				}
				req = httptest.NewRequest(http.MethodPost, target, strings.NewReader(test.body))
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := pass(t, engine, req)

			require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
			require.NoError(t, gotErr)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestFormFile(t *testing.T) {
	tests := []struct {
		name          string
		contentType   string
		body          string
		parts         []formPart
		field         string
		options       rest.FormOptions
		removeBacking bool
		wantContent   string
		wantName      string
		wantSize      int64
		wantStatus    int
		wantCause     error
		wantOpenError bool
	}{
		{
			name: "returns first uploaded file",
			parts: []formPart{
				{field: "avatar", filename: "first.png", content: "first"},
				{field: "avatar", filename: "second.png", content: "second-content"},
			},
			field:       "avatar",
			wantContent: "first",
			wantName:    "first.png",
			wantSize:    5,
		},
		{
			name:       "missing multipart file",
			parts:      []formPart{{field: "title", content: "Luna"}},
			field:      "avatar",
			wantStatus: http.StatusBadRequest,
			wantCause:  http.ErrMissingFile,
		},
		{
			name:        "missing urlencoded file",
			contentType: "application/x-www-form-urlencoded",
			body:        "name=luna",
			field:       "avatar",
			wantStatus:  http.StatusBadRequest,
			wantCause:   http.ErrMissingFile,
		},
		{
			name: "unreadable spilled file",
			parts: []formPart{
				{field: "title", content: "Luna"},
				{field: "avatar", filename: "photo.jpg", content: strings.Repeat("x", 1<<10)},
			},
			field:         "avatar",
			options:       rest.FormOptions{MaxMemory: 1},
			removeBacking: true,
			wantOpenError: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var dir string
			if test.removeBacking {
				dir = t.TempDir()
				t.Setenv("TMPDIR", dir)
			}

			opts := testOptions{}
			if test.removeBacking {
				opts.Middleware = func(chain *[]rest.Middleware) {
					*chain = append(*chain, middleware.BodyLimit(1<<20))
				}
			}
			engine := newEngine(opts)

			var (
				gotContent string
				gotName    string
				gotSize    int64
				gotErr     error
			)
			engine.Post("/", func(c *rest.Context) error {
				if test.removeBacking {
					if _, err := c.Req.FormValue("title", test.options); err != nil {
						return err
					}
					entries, err := os.ReadDir(dir)
					if err != nil {
						return err
					}
					if len(entries) != 1 {
						return errors.New("upload did not spill to a temporary file")
					}
					if err := os.Remove(filepath.Join(dir, entries[0].Name())); err != nil {
						return err
					}
				}

				file, header, err := c.Req.FormFile(test.field, test.options)
				gotErr = err
				if err != nil {
					return c.NoContent()
				}
				gotName = header.Filename
				gotSize = header.Size
				data, readErr := io.ReadAll(file)
				closeErr := file.Close()
				if readErr != nil {
					return readErr
				}
				if closeErr != nil {
					return closeErr
				}
				gotContent = string(data)

				return c.NoContent()
			})

			var req *http.Request
			if len(test.parts) > 0 {
				req = formMultipartRequest(t, test.parts...)
			} else {
				req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := pass(t, engine, req)

			require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
			if test.wantOpenError {
				require.Error(t, gotErr)
				assert.IsType(t, &os.PathError{}, gotErr)
				assert.True(t, os.IsNotExist(gotErr))
				assert.Empty(t, gotContent)
				assert.Empty(t, gotName)
				assert.Zero(t, gotSize)
				return
			}
			if test.wantStatus == 0 {
				require.NoError(t, gotErr)
				assert.Equal(t, test.wantContent, gotContent)
				assert.Equal(t, test.wantName, gotName)
				assert.Equal(t, test.wantSize, gotSize)
				return
			}

			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
			if test.wantCause != nil {
				assert.ErrorIs(t, gotErr, test.wantCause)
			}
			assert.Empty(t, gotContent)
			assert.Empty(t, gotName)
			assert.Zero(t, gotSize)
		})
	}
}

func TestNewUploadMetadata(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		size     int64
		wantName string
		wantExt  string
	}{
		{
			name:     "nested filename uses base and lowercases fallback extension",
			filename: "folder/photo.PNG",
			size:     42,
			wantName: "photo.PNG",
			wantExt:  "png",
		},
		{
			name:     "filename without extension",
			filename: "README",
			size:     7,
			wantName: "README",
			wantExt:  "",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			upload := rest.NewUpload(&multipart.FileHeader{Filename: test.filename, Size: test.size})

			assert.Equal(t, test.wantName, upload.Name())
			assert.Equal(t, test.size, upload.Size())
			assert.Equal(t, "application/octet-stream", upload.ContentType())
			assert.Equal(t, test.wantExt, upload.Extension())
		})
	}
}

func TestUploadDetectsTypeFromBytes(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		data     []byte
		wantType string
		wantExt  string
	}{
		{
			name:     "short PNG header overrides filename extension",
			filename: "picture.dat",
			data:     []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"),
			wantType: "image/png",
			wantExt:  "png",
		},
		{
			name:     "GIF header overrides filename extension",
			filename: "animation.bin",
			data:     []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00"),
			wantType: "image/gif",
			wantExt:  "gif",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine()
			var got struct {
				contentType string
				extension   string
				name        string
				size        int64
				data        []byte
			}
			engine.Post("/", func(c *rest.Context) error {
				var form struct {
					Avatar *rest.Upload `form:"avatar"`
				}
				if err := c.Req.BindFormInto(&form); err != nil {
					return err
				}
				if form.Avatar == nil {
					return errors.New("upload is missing")
				}

				got.contentType = form.Avatar.ContentType()
				got.extension = form.Avatar.Extension()
				got.name = form.Avatar.Name()
				got.size = form.Avatar.Size()
				data, err := formReadUpload(form.Avatar)
				if err != nil {
					return err
				}
				got.data = data

				return c.NoContent()
			})

			req := formMultipartRequest(t, formPart{
				field:    "avatar",
				filename: test.filename,
				content:  string(test.data),
			})
			resp := pass(t, engine, req)

			require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
			assert.Equal(t, test.wantType, got.contentType)
			assert.Equal(t, test.wantExt, got.extension)
			assert.Equal(t, test.filename, got.name)
			assert.Equal(t, int64(len(test.data)), got.size)
			assert.Equal(t, test.data, got.data)
		})
	}
}

func TestUploadFallbackMetadata(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		content  string
		options  rest.FormOptions
		remove   bool
		wantType string
		wantExt  string
	}{
		{
			name:     "empty file keeps octet-stream and filename extension",
			filename: "empty.png",
			wantType: "application/octet-stream",
			wantExt:  "png",
		},
		{
			name:     "empty file lowercases filename extension",
			filename: "EMPTY.PNG",
			wantType: "application/octet-stream",
			wantExt:  "png",
		},
		{
			name:     "empty file without filename extension",
			filename: "README",
			wantType: "application/octet-stream",
			wantExt:  "",
		},
		{
			name:     "unreadable spilled file falls back to filename",
			filename: "photo.jpg",
			content:  strings.Repeat("x", 1<<10),
			options:  rest.FormOptions{MaxMemory: 1},
			remove:   true,
			wantType: "application/octet-stream",
			wantExt:  "jpg",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var dir string
			if test.remove {
				dir = t.TempDir()
				t.Setenv("TMPDIR", dir)
			}

			engine := newEngine(testOptions{Middleware: func(chain *[]rest.Middleware) {
				*chain = append(*chain, middleware.BodyLimit(1<<20))
			}})
			var got struct {
				contentType string
				extension   string
				name        string
				size        int64
			}
			engine.Post("/", func(c *rest.Context) error {
				var form struct {
					Avatar *rest.Upload `form:"avatar"`
				}
				if err := c.Req.BindFormInto(&form, test.options); err != nil {
					return err
				}
				if form.Avatar == nil {
					return errors.New("upload is missing")
				}
				if test.remove {
					entries, err := os.ReadDir(dir)
					if err != nil {
						return err
					}
					if len(entries) != 1 {
						return errors.New("upload did not spill to a temporary file")
					}
					if err := os.Remove(filepath.Join(dir, entries[0].Name())); err != nil {
						return err
					}
				}

				got.contentType = form.Avatar.ContentType()
				got.extension = form.Avatar.Extension()
				got.name = form.Avatar.Name()
				got.size = form.Avatar.Size()

				return c.NoContent()
			})

			req := formMultipartRequest(t, formPart{
				field:    "avatar",
				filename: test.filename,
				content:  test.content,
			})
			resp := pass(t, engine, req)

			require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
			assert.Equal(t, test.wantType, got.contentType)
			assert.Equal(t, test.wantExt, got.extension)
			assert.Equal(t, test.filename, got.name)
			assert.Equal(t, int64(len(test.content)), got.size)
		})
	}
}

func TestUploadCachesDetection(t *testing.T) {
	tests := []struct {
		name           string
		extensionFirst bool
		wantType       string
		wantExt        string
	}{
		{
			name:           "content type first",
			extensionFirst: false,
			wantType:       "image/png",
			wantExt:        "png",
		},
		{
			name:           "extension first",
			extensionFirst: true,
			wantType:       "image/png",
			wantExt:        "png",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)

			engine := newEngine(testOptions{Middleware: func(chain *[]rest.Middleware) {
				*chain = append(*chain, middleware.BodyLimit(1<<20))
			}})
			var (
				gotType string
				gotExt  string
			)
			engine.Post("/", func(c *rest.Context) error {
				var form struct {
					Avatar *rest.Upload `form:"avatar"`
				}
				if err := c.Req.BindFormInto(&form, rest.FormOptions{MaxMemory: 1}); err != nil {
					return err
				}
				if form.Avatar == nil {
					return errors.New("upload is missing")
				}

				var first string
				if test.extensionFirst {
					first = form.Avatar.Extension()
				} else {
					first = form.Avatar.ContentType()
				}

				entries, err := os.ReadDir(dir)
				if err != nil {
					return err
				}
				if len(entries) != 1 {
					return errors.New("upload did not spill to a temporary file")
				}
				if err := os.Remove(filepath.Join(dir, entries[0].Name())); err != nil {
					return err
				}

				if test.extensionFirst {
					gotExt = first
					gotType = form.Avatar.ContentType()
				} else {
					gotType = first
					gotExt = form.Avatar.Extension()
				}

				return c.NoContent()
			})

			content := append(
				[]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"),
				bytes.Repeat([]byte("x"), 1<<10)...,
			)
			req := formMultipartRequest(t, formPart{
				field:    "avatar",
				filename: "picture.dat",
				content:  string(content),
			})
			resp := pass(t, engine, req)

			require.Equal(t, http.StatusNoContent, resp.Code, resp.Body.String())
			assert.Equal(t, test.wantType, gotType)
			assert.Equal(t, test.wantExt, gotExt)
		})
	}
}

func TestMultipartTempFilesRemovedAfterRequest(t *testing.T) {
	tests := []struct {
		name       string
		bind       bool
		fail       bool
		wantStatus int
	}{
		{name: "FormFile success", wantStatus: http.StatusNoContent},
		{name: "BindForm success", bind: true, wantStatus: http.StatusNoContent},
		{name: "FormFile handler error", fail: true, wantStatus: http.StatusInternalServerError},
		{name: "BindForm handler error", bind: true, fail: true, wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)

			engine := newEngine(testOptions{Middleware: func(chain *[]rest.Middleware) {
				*chain = append(*chain, middleware.BodyLimit(1<<20))
			}})
			var spilled int
			engine.Post("/upload", func(c *rest.Context) error {
				if test.bind {
					var form struct {
						Avatar *rest.Upload `form:"avatar"`
					}
					if err := c.Req.BindFormInto(&form, rest.FormOptions{MaxMemory: 1}); err != nil {
						return err
					}
				} else {
					file, _, err := c.Req.FormFile("avatar", rest.FormOptions{MaxMemory: 1})
					if err != nil {
						return err
					}
					if err := file.Close(); err != nil {
						return err
					}
				}

				entries, err := os.ReadDir(dir)
				if err != nil {
					return err
				}
				spilled = len(entries)
				if test.fail {
					return errors.New("handler failure")
				}

				return c.NoContent()
			})

			req := formMultipartRequest(t, formPart{
				field:    "avatar",
				filename: "picture.png",
				content:  strings.Repeat("x", 1<<10),
			})
			req.URL.Path = "/upload"
			resp := pass(t, engine, req)

			require.Equal(t, test.wantStatus, resp.Code, resp.Body.String())
			assert.NotZero(t, spilled, "upload stayed in memory; the memory threshold was not applied")

			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			assert.Empty(t, entries, "temporary files remain after the request")
		})
	}
}

func TestFormLimits(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		target      string
		body        string
		parts       []formPart
		bind        bool
		options     rest.FormOptions
		wantStatus  int
		wantErr     error
	}{
		{
			name:        "duplicates and query do not increase field count",
			contentType: "application/x-www-form-urlencoded",
			target:      "/?ignored=1&name=query",
			body:        "name=luna&name=second&age=3",
			options:     rest.FormOptions{MaxFields: 2},
			wantStatus:  http.StatusNoContent,
		},
		{
			name:        "too many fields",
			contentType: "application/x-www-form-urlencoded",
			body:        "name=luna&age=3",
			options:     rest.FormOptions{MaxFields: 1},
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantErr:     rest.ErrTooManyFields,
		},
		{
			name: "non-positive limits are unlimited",
			parts: []formPart{
				{field: "title", content: "Luna"},
				{field: "avatar", filename: "a.png", content: "1234"},
				{field: "cover", filename: "b.png", content: "5678"},
			},
			options:    rest.FormOptions{MaxFields: -1, MaxFiles: -1, MaxUploadBytes: -1},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "file count at limit",
			parts: []formPart{
				{field: "avatar", filename: "a.png", content: "1234"},
				{field: "cover", filename: "b.png", content: "5678"},
			},
			options:    rest.FormOptions{MaxFiles: 2},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "too many files",
			parts: []formPart{
				{field: "title", content: "Luna"},
				{field: "avatar", filename: "a.png", content: "1"},
				{field: "cover", filename: "b.png", content: "2"},
				{field: "gallery", filename: "c.png", content: "3"},
			},
			options:    rest.FormOptions{MaxFiles: 2},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErr:    rest.ErrTooManyFiles,
		},
		{
			name: "BindFormInto enforces file limit",
			parts: []formPart{
				{field: "avatar", filename: "a.png", content: "1"},
				{field: "cover", filename: "b.png", content: "2"},
			},
			bind:       true,
			options:    rest.FormOptions{MaxFiles: 1},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErr:    rest.ErrTooManyFiles,
		},
		{
			name: "combined upload bytes at limit",
			parts: []formPart{
				{field: "avatar", filename: "a.png", content: "12345"},
				{field: "cover", filename: "b.png", content: "67890"},
			},
			options:    rest.FormOptions{MaxUploadBytes: 10},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "combined upload bytes exceed limit",
			parts: []formPart{
				{field: "avatar", filename: "a.png", content: "123456"},
				{field: "cover", filename: "b.png", content: "67890"},
			},
			options:    rest.FormOptions{MaxUploadBytes: 10},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErr:    rest.ErrUploadsTooLarge,
		},
		{
			name: "field limit is checked before file and size limits",
			parts: []formPart{
				{field: "title", content: "Luna"},
				{field: "note", content: "extra"},
				{field: "avatar", filename: "a.png", content: "1234"},
				{field: "cover", filename: "b.png", content: "5678"},
			},
			options: rest.FormOptions{
				MaxFields:      1,
				MaxFiles:       1,
				MaxUploadBytes: 1,
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErr:    rest.ErrTooManyFields,
		},
		{
			name: "file limit is checked before upload size limit",
			parts: []formPart{
				{field: "title", content: "Luna"},
				{field: "avatar", filename: "a.png", content: "1234"},
				{field: "cover", filename: "b.png", content: "5678"},
			},
			options: rest.FormOptions{
				MaxFields:      1,
				MaxFiles:       1,
				MaxUploadBytes: 1,
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErr:    rest.ErrTooManyFiles,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine()
			var gotErr error
			engine.Post("/", func(c *rest.Context) error {
				if test.bind {
					var form struct {
						Name string `form:"name"`
						Age  string `form:"age"`
					}
					gotErr = c.Req.BindFormInto(&form, test.options)
				} else {
					_, gotErr = c.Req.FormValue("name", test.options)
				}
				if gotErr != nil {
					return gotErr
				}

				return c.NoContent()
			})

			var req *http.Request
			if len(test.parts) > 0 {
				req = formMultipartRequest(t, test.parts...)
			} else {
				target := test.target
				if target == "" {
					target = "/"
				}
				req = httptest.NewRequest(http.MethodPost, target, strings.NewReader(test.body))
				req.Header.Set("Content-Type", test.contentType)
			}
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code, resp.Body.String())
			if test.wantErr == nil {
				assert.NoError(t, gotErr)
				return
			}

			require.Error(t, gotErr)
			assert.ErrorIs(t, gotErr, test.wantErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, http.StatusRequestEntityTooLarge, restErr.Status)
		})
	}
}

func TestFormOptionResolution(t *testing.T) {
	tests := []struct {
		name       string
		options    []rest.FormOptions
		wantStatus int
		wantErr    error
	}{
		{
			name:       "no options uses defaults",
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "single restrictive option is applied",
			options:    []rest.FormOptions{{MaxFields: 1}},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErr:    rest.ErrTooManyFields,
		},
		{
			name: "later permissive option replaces earlier limits",
			options: []rest.FormOptions{
				{MaxFields: 1},
				{},
			},
			wantStatus: http.StatusNoContent,
		},
		{
			name: "later restrictive option replaces earlier defaults",
			options: []rest.FormOptions{
				{},
				{MaxFields: 1},
			},
			wantStatus: http.StatusRequestEntityTooLarge,
			wantErr:    rest.ErrTooManyFields,
		},
		{
			name: "last option replaces whole option set",
			options: []rest.FormOptions{
				{MaxFields: 1},
				{MaxFiles: 1},
			},
			wantStatus: http.StatusNoContent,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine()
			var gotErr error
			engine.Post("/", func(c *rest.Context) error {
				_, gotErr = c.Req.FormValue("name", test.options...)
				if gotErr != nil {
					return gotErr
				}
				return c.NoContent()
			})

			req := httptest.NewRequest(
				http.MethodPost,
				"/",
				strings.NewReader("name=luna&age=3"),
			)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code, resp.Body.String())
			if test.wantErr == nil {
				assert.NoError(t, gotErr)
				return
			}
			require.Error(t, gotErr)
			assert.ErrorIs(t, gotErr, test.wantErr)
		})
	}
}

func TestFormCachesFirstParse(t *testing.T) {
	tests := []struct {
		name          string
		first         rest.FormOptions
		second        rest.FormOptions
		fileSecond    bool
		wantFirstErr  error
		wantSecondErr error
		wantStatus    int
	}{
		{
			name:          "restrictive first parse caches field error",
			first:         rest.FormOptions{MaxFields: 1},
			second:        rest.FormOptions{},
			wantFirstErr:  rest.ErrTooManyFields,
			wantSecondErr: rest.ErrTooManyFields,
			wantStatus:    http.StatusRequestEntityTooLarge,
		},
		{
			name:       "permissive first parse ignores later field limit",
			first:      rest.FormOptions{},
			second:     rest.FormOptions{MaxFields: 1},
			wantStatus: http.StatusNoContent,
		},
		{
			name:          "file access reuses cached upload limit error",
			first:         rest.FormOptions{MaxUploadBytes: 1},
			second:        rest.FormOptions{},
			fileSecond:    true,
			wantFirstErr:  rest.ErrUploadsTooLarge,
			wantSecondErr: rest.ErrUploadsTooLarge,
			wantStatus:    http.StatusRequestEntityTooLarge,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			engine := newEngine()
			var (
				firstErr  error
				secondErr error
			)
			engine.Post("/", func(c *rest.Context) error {
				_, firstErr = c.Req.FormValue("name", test.first)
				if test.fileSecond {
					_, _, secondErr = c.Req.FormFile("avatar", test.second)
				} else {
					_, secondErr = c.Req.FormValue("name", test.second)
				}
				if firstErr != nil {
					return firstErr
				}
				if secondErr != nil {
					return secondErr
				}

				return c.NoContent()
			})

			var req *http.Request
			if test.fileSecond {
				req = formMultipartRequest(t,
					formPart{field: "name", content: "luna"},
					formPart{field: "avatar", filename: "a.png", content: "data"},
				)
			} else {
				req = httptest.NewRequest(
					http.MethodPost,
					"/",
					strings.NewReader("name=luna&age=3"),
				)
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code, resp.Body.String())
			if test.wantFirstErr == nil {
				assert.NoError(t, firstErr)
			} else {
				assert.ErrorIs(t, firstErr, test.wantFirstErr)
			}
			if test.wantSecondErr == nil {
				assert.NoError(t, secondErr)
			} else {
				assert.ErrorIs(t, secondErr, test.wantSecondErr)
			}
		})
	}
}

func TestFormParseErrors(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		limit       int64
		useFile     bool
		wantStatus  int
	}{
		{
			name:        "unsupported media type",
			contentType: "application/json",
			body:        `{"name":"luna"}`,
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "malformed content type",
			contentType: "application/x-www-form-urlencoded; charset",
			body:        "name=luna",
			wantStatus:  http.StatusUnsupportedMediaType,
		},
		{
			name:        "malformed urlencoded body",
			contentType: "application/x-www-form-urlencoded",
			body:        "name=%zz",
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "malformed multipart body through FormFile",
			contentType: "multipart/form-data; boundary=missing",
			body:        "not a multipart body",
			useFile:     true,
			wantStatus:  http.StatusBadRequest,
		},
		{
			name:        "body limit error maps to 413",
			contentType: "application/x-www-form-urlencoded",
			body:        "name=luna",
			limit:       4,
			wantStatus:  http.StatusRequestEntityTooLarge,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts := testOptions{}
			if test.limit > 0 {
				opts.Middleware = func(chain *[]rest.Middleware) {
					*chain = append(*chain, middleware.BodyLimit(test.limit))
				}
			}
			engine := newEngine(opts)
			var gotErr error
			engine.Post("/", func(c *rest.Context) error {
				if test.useFile {
					_, _, gotErr = c.Req.FormFile("avatar")
				} else {
					_, gotErr = c.Req.FormValue("name")
				}
				return gotErr
			})

			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			req.Header.Set("Content-Type", test.contentType)
			resp := pass(t, engine, req)

			assert.Equal(t, test.wantStatus, resp.Code, resp.Body.String())
			require.Error(t, gotErr)
			var restErr rest.Error
			require.ErrorAs(t, gotErr, &restErr)
			assert.Equal(t, test.wantStatus, restErr.Status)
		})
	}
}
