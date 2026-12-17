package rest

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

// The generic bind methods allocate T, bind it from the body or a named source,
// and return the zero value of T alongside any error. Use the matching *Into
// method to bind into an existing value.

func (r *Request) Bind[T any]() (T, error) {
	return bindAs[T](r.BindInto)
}

func (r *Request) BindJSON[T any]() (T, error) {
	return bindAs[T](r.BindJSONInto)
}

func (r *Request) BindXML[T any]() (T, error) {
	return bindAs[T](r.BindXMLInto)
}

func (r *Request) BindForm[T any]() (T, error) {
	return bindAs[T](r.BindFormInto)
}

func (r *Request) BindPath[T any]() (T, error) {
	return bindAs[T](r.BindPathInto)
}

func (r *Request) BindQuery[T any]() (T, error) {
	return bindAs[T](r.BindQueryInto)
}

func (r *Request) BindHeader[T any]() (T, error) {
	return bindAs[T](r.BindHeaderInto)
}

func (r *Request) BindCookie[T any]() (T, error) {
	return bindAs[T](r.BindCookieInto)
}

// Validate binds a fresh T from the body and validates it.
func (r *Request) Validate[T any]() (T, error) {
	return bindAs[T](r.ValidateInto)
}

// BindInto binds the body into v according to Content-Type. It never merges query
// or path values. Binding writes in place, so fields visited before an error may
// already hold new values. Body decoders should be called once per request.
func (r *Request) BindInto(v any) error {
	mediaType, err := r.mediaType()
	if err != nil {
		return err
	}

	switch {
	case mediaType == "application/json", strings.HasSuffix(mediaType, "+json"):
		return r.BindJSONInto(v)
	case mediaType == "application/xml", mediaType == "text/xml",
		strings.HasSuffix(mediaType, "+xml"):
		return r.BindXMLInto(v)
	case mediaType == "application/x-www-form-urlencoded", mediaType == "multipart/form-data":
		return r.BindFormInto(v)
	default:
		return errUnsupportedMediaType
	}
}

// BindJSONInto decodes exactly one JSON value using encoding/json semantics.
func (r *Request) BindJSONInto(v any) error {
	dec := json.NewDecoder(r.Body())
	if r.deps.settings.disallowUnknownJSONFields {
		dec.DisallowUnknownFields()
	}

	if err := dec.Decode(v); err != nil {
		return bindError(err)
	}

	var extra any
	err := dec.Decode(&extra)
	if err == io.EOF {
		return nil
	}
	if err == nil {
		err = errors.New("multiple JSON values")
	}

	return bindError(err)
}

// BindXMLInto decodes one document and permits only whitespace and comments
// after it.
func (r *Request) BindXMLInto(v any) error {
	dec := xml.NewDecoder(r.Body())
	if err := dec.Decode(v); err != nil {
		return bindError(err)
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return bindError(err)
		}

		switch tok := tok.(type) {
		case xml.CharData:
			if len(bytes.TrimSpace(tok)) == 0 {
				continue
			}
		case xml.Comment:
			continue
		}

		return bindError(errors.New("unexpected content after XML document"))
	}
}

// BindFormInto binds form fields and multipart uploads into v. Only
// application/x-www-form-urlencoded and multipart/form-data are accepted; any
// other Content-Type reports 415 rather than silently binding nothing.
func (r *Request) BindFormInto(v any) error {
	form, err := r.form()
	if err != nil {
		return err
	}

	if err := bindValues(v, "form", form.Values); err != nil {
		return err
	}

	bindUploads(v, form.Files)
	return nil
}

// BindPathInto binds path parameters into v by their path tag.
func (r *Request) BindPathInto(v any) error {
	return bindFields(v, "path", func(name string) []string {
		if v := r.Param(name); v != "" {
			return []string{v}
		}
		return nil
	})
}

// BindQueryInto binds query parameters into v by their query tag.
func (r *Request) BindQueryInto(v any) error {
	values, err := r.QueryValues()
	if err != nil {
		return err
	}
	return bindValues(v, "query", values)
}

// BindHeaderInto binds request headers into v by their header tag.
func (r *Request) BindHeaderInto(v any) error {
	return bindFields(v, "header", r.raw.Header.Values)
}

// BindCookieInto binds request cookies into v by their cookie tag.
func (r *Request) BindCookieInto(v any) error {
	vs := make(url.Values)
	for _, cookie := range r.raw.Cookies() {
		vs.Add(cookie.Name, cookie.Value)
	}

	return bindValues(v, "cookie", vs)
}

// ValidateInto binds the body into v and validates it. Binding writes in place,
// so fields visited before an error may already hold new values.
func (r *Request) ValidateInto(v any) error {
	if err := r.BindInto(v); err != nil {
		return err
	}

	failures, err := validation.Validator{}.Validate(r.Context(), validation.Input{Target: v})
	if err != nil {
		return err
	}

	if failures.Any() {
		return failures
	}

	return nil
}

// FormValue reads a body field, excluding query parameters.
func (r *Request) FormValue(name string) (string, error) {
	form, err := r.form()
	if err != nil {
		return "", err
	}
	return form.Values.Get(name), nil
}

// FormFile opens the first upload with the given name. The caller must close
// the returned file.
func (r *Request) FormFile(name string) (multipart.File, *multipart.FileHeader, error) {
	form, err := r.form()
	if err != nil {
		return nil, nil, err
	}

	files := form.Files[name]
	if len(files) == 0 {
		return nil, nil, &httpError{code: http.StatusBadRequest, err: http.ErrMissingFile}
	}

	f, err := files[0].Open()
	if err != nil {
		return nil, nil, bindError(err)
	}
	return f, files[0], nil
}

// mediaType returns the parsed Content-Type of the request body.
func (r *Request) mediaType() (string, error) {
	typ, _, err := mime.ParseMediaType(r.raw.Header.Get("Content-Type"))
	if err != nil {
		return "", &httpError{code: http.StatusUnsupportedMediaType, err: err}
	}
	return typ, nil
}

// form parses and caches the request form through net/http.
func (r *Request) form() (Form, error) {
	if r.formState.done {
		return r.formBody, r.formState.err
	}

	r.formState.done = true

	mediaType, err := r.mediaType()
	if err != nil {
		r.formState.err = err
		return r.formBody, r.formState.err
	}

	switch mediaType {
	case "application/x-www-form-urlencoded", "multipart/form-data":
	default:
		r.formState.err = errUnsupportedMediaType
		return r.formBody, r.formState.err
	}

	r.armReadDeadline()

	r.formBody, r.formState.err = parseForm(r.raw, mediaType, r.deps.settings.multipartMemory, r.limits)
	if r.formState.err != nil {
		r.formState.err = bindError(r.formState.err)
	}

	return r.formBody, r.formState.err
}

// bindAs is the single implementation behind the generic methods. An error
// discards the partially bound value.
func bindAs[T any](bind func(any) error) (T, error) {
	var v T
	if err := bind(&v); err != nil {
		var zero T
		return zero, err
	}
	return v, nil
}
