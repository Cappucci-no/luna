package rest

import (
	"errors"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
)

// These errors report a form that exceeds the limits of its route. They carry no
// request-specific cause: the reply path answers them with 413.
var (
	ErrTooManyFields   = errors.New("rest: request has too many form fields")
	ErrTooManyFiles    = errors.New("rest: request has too many uploaded files")
	ErrUploadsTooLarge = errors.New("rest: uploaded files exceed the size limit")
)

// Form is the parsed request form: text values and uploaded files.
type Form struct {
	Values url.Values
	Files  map[string][]*multipart.FileHeader
}

// parseForm parses the request form through net/http. maxMemory is the multipart
// in-memory threshold; the request body limit was already applied at the request
// boundary, so parsing never applies it a second time. limits caps the shape of the
// parsed form. The returned values alias the parsed request, which owns them for
// the rest of the request.
//
// The media type picks the parser explicitly: ParseMultipartForm calls ParseForm
// without reporting its error and then answers ErrNotMultipart, which would cache
// an empty form and hide read, limit, and escape errors from a urlencoded body.
func parseForm(r *http.Request, maxMemory int64, limits Limits) (Form, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return Form{}, err
	}

	if mediaType == "multipart/form-data" {
		if err := r.ParseMultipartForm(maxMemory); err != nil {
			return Form{}, err
		}

		form := Form{Values: r.PostForm, Files: r.MultipartForm.File}
		if err := form.check(limits); err != nil {
			return Form{}, err
		}

		return form, nil
	}

	if err := r.ParseForm(); err != nil {
		return Form{}, err
	}

	form := Form{Values: r.PostForm}
	if err := form.check(limits); err != nil {
		return Form{}, err
	}

	return form, nil
}

// check reports the first limit the parsed form exceeds. Every limit is disabled
// by a non-positive value, so a default configuration only caps what it must.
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
