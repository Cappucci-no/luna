package rest

import (
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"reflect"
	"strings"
	"sync"

	"github.com/Cappucci-no/luna/validation"
)

var (
	ErrTooManyFields   = errors.New("rest: request has too many form fields")
	ErrTooManyFiles    = errors.New("rest: request has too many uploaded files")
	ErrUploadsTooLarge = errors.New("rest: uploaded files exceed the size limit")
)

type Form struct {
	Values url.Values
	Files  map[string][]*multipart.FileHeader
}

func (r *Request) FormValue(name string) (string, error) {
	form, err := r.form("")
	if err != nil {
		return "", err
	}
	return form.Values.Get(name), nil
}

func (r *Request) FormFile(name string) (multipart.File, *multipart.FileHeader, error) {
	form, err := r.form("")
	if err != nil {
		return nil, nil, err
	}

	files := form.Files[name]
	if len(files) == 0 {
		return nil, nil, &httpError{
			code: http.StatusBadRequest,
			err:  http.ErrMissingFile,
		}
	}

	f, err := files[0].Open()
	if err != nil {
		return nil, nil, bindError(err)
	}
	return f, files[0], nil
}

var _ validation.File = (*Upload)(nil)

const sniffLen = 512

type Upload struct {
	header *multipart.FileHeader

	once        sync.Once
	contentType string
	extension   string
}

func NewUpload(header *multipart.FileHeader) *Upload {
	return &Upload{header: header}
}

func (u *Upload) Name() string {
	return path.Base(u.header.Filename)
}

func (u *Upload) Size() int64 {
	return u.header.Size
}

func (u *Upload) Open() (multipart.File, error) {
	return u.header.Open()
}

func (u *Upload) ContentType() string {
	u.detect()

	return u.contentType
}

func (u *Upload) Extension() string {
	u.detect()

	return u.extension
}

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

func (r *Request) form(mediaType string) (Form, error) {
	if r.formState.done {
		return r.formBody, r.formState.err
	}
	if !r.bodyArmed {
		return r.formBody, ErrBodyNotReady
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

	r.armReadDeadline()

	r.formBody, r.formState.err = parseForm(
		r.raw, mediaType, r.multipartMemory, r.limits,
	)
	if r.formState.err != nil {
		r.formState.err = bindError(r.formState.err)
	}

	return r.formBody, r.formState.err
}

func parseForm(r *http.Request, mediaType string, maxMemory int64, limits Limits) (Form, error) {
	var form Form
	if mediaType == "multipart/form-data" {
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
	if err := form.check(limits); err != nil {
		return Form{}, err
	}
	return form, nil
}

func (f Form) check(limits Limits) error {
	if limits.Fields > 0 && len(f.Values) > limits.Fields {
		return ErrTooManyFields
	}

	if limits.Files <= 0 && limits.Uploads <= 0 {
		return nil
	}

	total := 0
	for _, headers := range f.Files {
		total += len(headers)
	}
	if limits.Files > 0 && total > limits.Files {
		return ErrTooManyFiles
	}

	if limits.Uploads > 0 {
		var size int64
		for _, headers := range f.Files {
			for _, header := range headers {
				size += header.Size
			}
		}
		if size > limits.Uploads {
			return ErrUploadsTooLarge
		}
	}

	return nil
}

func bindUploads(v any, files map[string][]*multipart.FileHeader) {
	rv := reflect.ValueOf(v).Elem()
	t := rv.Type()

	for i := 0; i < rv.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}

		name := f.Tag.Get("form")
		if name == "" {
			name, _, _ = strings.Cut(f.Tag.Get("json"), ",")
		}
		if name == "" || name == "-" {
			continue
		}

		headers := files[name]
		if len(headers) == 0 {
			continue
		}

		fv := rv.Field(i)
		switch fv.Type() {
		case reflect.TypeFor[*Upload]():
			fv.Set(reflect.ValueOf(NewUpload(headers[0])))
		case reflect.TypeFor[[]*Upload]():
			uploads := make([]*Upload, len(headers))
			for j, header := range headers {
				uploads[j] = NewUpload(header)
			}
			fv.Set(reflect.ValueOf(uploads))
		}
	}
}
