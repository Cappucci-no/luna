package rest

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/Cappucci-no/luna/validation"
)

var (
	// ErrTooManyFields is returned when a form exceeds its field limit.
	ErrTooManyFields = errors.New("rest: request has too many form fields")

	// ErrTooManyFiles is returned when a form exceeds its file count limit.
	ErrTooManyFiles = errors.New("rest: request has too many uploaded files")

	// ErrUploadsTooLarge is returned when uploaded files exceed the total size limit.
	ErrUploadsTooLarge = errors.New("rest: uploaded files exceed the size limit")

	_ validation.File = (*Upload)(nil)
)

const (
	defaultMultipartMemory int64 = 32 << 20
	sniffLen                     = 512
)

type (
	// FormOptions controls form parsing and optional input limits. Zero values use
	// the multipart default and leave fields, files, and upload bytes unlimited.
	FormOptions struct {
		// MaxMemory is the number of multipart bytes kept in memory before spilling to disk.
		MaxMemory int64
		MaxFields int
		MaxFiles  int
		// MaxUploadBytes bounds the combined size of uploaded files.
		MaxUploadBytes int64
	}

	// A Form holds parsed form values and uploaded files.
	Form struct {
		Values url.Values
		Files  map[string][]*multipart.FileHeader
	}

	// An Upload represents an uploaded file with lazily detected content type and extension.
	Upload struct {
		header *multipart.FileHeader

		once        sync.Once
		contentType string
		extension   string
	}
)

// NewUpload wraps a multipart file header as an Upload.
//
//	upload := rest.NewUpload(header)
func NewUpload(header *multipart.FileHeader) *Upload {
	return &Upload{header: header}
}

// FormValue returns the first form value for name.
// It parses the form on first access and returns a binding error for malformed input.
//
//	value, err := c.Req.FormValue("name")
func (r *Request) FormValue(name string, options ...FormOptions) (string, error) {
	form, err := r.form("", resolveFormOptions(options))
	if err != nil {
		return "", err
	}

	return form.Values.Get(name), nil
}

// FormFile returns the first uploaded file for name.
// It parses the form on first access and returns a binding error for malformed input.
// A missing file returns a 400 Error wrapping http.ErrMissingFile.
//
//	file, header, err := c.Req.FormFile("avatar")
func (r *Request) FormFile(name string, options ...FormOptions) (multipart.File, *multipart.FileHeader, error) {
	form, err := r.form("", resolveFormOptions(options))
	if err != nil {
		return nil, nil, err
	}

	files := form.Files[name]
	if len(files) == 0 {
		return nil, nil, Error{
			Status: http.StatusBadRequest,
			Err:    http.ErrMissingFile,
		}
	}

	f, err := files[0].Open()
	if err != nil {
		return nil, nil, bindError(err)
	}

	return f, files[0], nil
}

// Name returns the file's base name.
func (u *Upload) Name() string {
	return path.Base(u.header.Filename)
}

// Size returns the upload size in bytes.
func (u *Upload) Size() int64 {
	return u.header.Size
}

// Open opens the uploaded file for reading. The caller must close it.
//
//	file, err := upload.Open()
func (u *Upload) Open() (multipart.File, error) {
	return u.header.Open()
}

// ContentType returns the detected media type, defaulting to "application/octet-stream".
func (u *Upload) ContentType() string {
	u.detect()

	return u.contentType
}

// Extension returns the detected extension without a leading dot, falling back to the filename.
func (u *Upload) Extension() string {
	u.detect()

	return u.extension
}

// detect sniffs content type and extension at most once.
func (u *Upload) detect() {
	u.once.Do(func() {
		u.contentType = "application/octet-stream"

		if ext := strings.TrimPrefix(path.Ext(u.header.Filename), "."); ext != "" {
			u.extension = strings.ToLower(ext)
		}

		file, err := u.header.Open()
		if err != nil {
			return
		}
		defer file.Close()

		var buf [sniffLen]byte
		n, err := io.ReadFull(file, buf[:])
		if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
			return
		}
		if n == 0 {
			return
		}

		media, _, _ := strings.Cut(http.DetectContentType(buf[:n]), ";")
		u.contentType = media

		if exts, err := mime.ExtensionsByType(media); err == nil && len(exts) > 0 {
			u.extension = strings.TrimPrefix(exts[0], ".")
		}
	})
}

// resolveFormOptions returns the last supplied option set, or zero defaults.
func resolveFormOptions(options []FormOptions) FormOptions {
	var resolved FormOptions
	for _, option := range options {
		resolved = option
	}

	return resolved
}

// form parses and caches the request form, reusing mediaType when it is non-empty.
// Options apply when the form is first parsed.
func (r *Request) form(mediaType string, options FormOptions) (Form, error) {
	if r.formState.done {
		return r.formBody, r.formState.err
	}
	r.formState.done = true

	if mediaType == "" {
		mediaType, r.formState.err = r.mediaType()
		if r.formState.err != nil {
			return r.formBody, r.formState.err
		}
	}

	switch mediaType {
	case "application/x-www-form-urlencoded", "multipart/form-data":
	default:
		r.formState.err = errUnsupportedMediaType
		return r.formBody, r.formState.err
	}

	r.formBody, r.formState.err = parseForm(
		r.raw, mediaType, options,
	)
	if r.formState.err != nil {
		r.formState.err = bindError(r.formState.err)
	}

	return r.formBody, r.formState.err
}

// parseForm parses the form according to mediaType and applies its options.
func parseForm(r *http.Request, mediaType string, options FormOptions) (Form, error) {
	var form Form
	if mediaType == "multipart/form-data" {
		maxMemory := options.MaxMemory
		if maxMemory <= 0 {
			maxMemory = defaultMultipartMemory
		}
		if err := r.ParseMultipartForm(maxMemory); err != nil {
			return Form{}, err
		}
		form.Files = r.MultipartForm.File
	} else {
		if err := r.ParseForm(); err != nil {
			return Form{}, err
		}
	}

	form.Values = r.PostForm
	if err := form.check(options); err != nil {
		return Form{}, err
	}

	return form, nil
}

// check reports the first field, file count, or upload size limit exceeded.
func (f Form) check(options FormOptions) error {
	if options.MaxFields > 0 && len(f.Values) > options.MaxFields {
		return ErrTooManyFields
	}

	if options.MaxFiles <= 0 && options.MaxUploadBytes <= 0 {
		return nil
	}

	total := 0
	for _, headers := range f.Files {
		total += len(headers)
	}
	if options.MaxFiles > 0 && total > options.MaxFiles {
		return ErrTooManyFiles
	}

	if options.MaxUploadBytes > 0 {
		var size int64
		for _, headers := range f.Files {
			for _, header := range headers {
				size += header.Size
			}
		}
		if size > options.MaxUploadBytes {
			return ErrUploadsTooLarge
		}
	}

	return nil
}
