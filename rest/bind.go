package rest

import (
	"bytes"
	"encoding"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

// DecodeOptions controls request decoding. Its zero value uses the decoder defaults.
type DecodeOptions struct {
	// DisallowUnknownJSONFields rejects JSON object members without a matching destination field.
	DisallowUnknownJSONFields bool
}

// Bind binds the request body based on its Content-Type.
//
//	user, err := c.Req.Bind[User]()
func (r *Request) Bind[T any](options ...DecodeOptions) (T, error) {
	var v T
	err := r.BindInto(&v, options...)
	return v, err
}

// BindJSON binds the JSON request body.
//
//	user, err := c.Req.BindJSON[User]()
func (r *Request) BindJSON[T any](options ...DecodeOptions) (T, error) {
	var v T
	err := r.BindJSONInto(&v, options...)
	return v, err
}

// BindXML binds the XML request body.
//
//	user, err := c.Req.BindXML[User]()
func (r *Request) BindXML[T any]() (T, error) {
	var v T
	err := r.BindXMLInto(&v)
	return v, err
}

// BindForm binds the form values and uploaded files.
//
//	form, err := c.Req.BindForm[Form](rest.FormOptions{MaxMemory: 1 << 20})
func (r *Request) BindForm[T any](options ...FormOptions) (T, error) {
	var v T
	err := r.BindFormInto(&v, options...)
	return v, err
}

// BindPath binds the path parameters.
//
//	params, err := c.Req.BindPath[Params]()
func (r *Request) BindPath[T any]() (T, error) {
	var v T
	err := r.BindPathInto(&v)
	return v, err
}

// BindQuery binds the query parameters.
//
//	params, err := c.Req.BindQuery[Params]()
func (r *Request) BindQuery[T any]() (T, error) {
	var v T
	err := r.BindQueryInto(&v)
	return v, err
}

// BindHeader binds the request headers.
//
//	headers, err := c.Req.BindHeader[Headers]()
func (r *Request) BindHeader[T any]() (T, error) {
	var v T
	err := r.BindHeaderInto(&v)
	return v, err
}

// BindCookie binds the request cookies.
//
//	cookies, err := c.Req.BindCookie[Cookies]()
func (r *Request) BindCookie[T any]() (T, error) {
	var v T
	err := r.BindCookieInto(&v)
	return v, err
}

// Validate binds and validates the request body.
//
//	user, err := c.Req.Validate[User]()
func (r *Request) Validate[T any](options ...DecodeOptions) (T, error) {
	var v T
	err := r.ValidateInto(&v, options...)
	return v, err
}

// BindInto binds the request body into v based on its Content-Type.
//
//	var user User
//	err := c.Req.BindInto(&user)
func (r *Request) BindInto(v any, options ...DecodeOptions) error {
	mediaType, err := r.mediaType()
	if err != nil {
		return err
	}

	switch {
	case mediaType == "application/json", strings.HasSuffix(mediaType, "+json"):
		return r.BindJSONInto(v, options...)
	case mediaType == "application/xml", mediaType == "text/xml",
		strings.HasSuffix(mediaType, "+xml"):
		return r.BindXMLInto(v)
	case mediaType == "application/x-www-form-urlencoded", mediaType == "multipart/form-data":
		return r.bindForm(v, mediaType, FormOptions{})
	default:
		return errUnsupportedMediaType
	}
}

// BindJSONInto binds the JSON request body into v.
//
//	var user User
//	err := c.Req.BindJSONInto(&user)
func (r *Request) BindJSONInto(v any, options ...DecodeOptions) error {
	dec := json.NewDecoder(r.Body())
	var decode DecodeOptions
	for _, option := range options {
		decode = option
	}
	if decode.DisallowUnknownJSONFields {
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

// BindXMLInto binds the XML request body into v.
//
//	var user User
//	err := c.Req.BindXMLInto(&user)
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

// BindFormInto binds form values and uploaded files into v.
//
//	var form Form
//	err := c.Req.BindFormInto(&form)
func (r *Request) BindFormInto(v any, options ...FormOptions) error {
	return r.bindForm(v, "", resolveFormOptions(options))
}

// BindPathInto binds the path parameters into v.
//
//	var params Params
//	err := c.Req.BindPathInto(&params)
func (r *Request) BindPathInto(v any) error {
	return bindFields(v, "path", func(name string) []string {
		if value := r.Param(name); value != "" {
			return []string{value}
		}

		return nil
	})
}

// BindQueryInto binds the query parameters into v.
//
//	var params Params
//	err := c.Req.BindQueryInto(&params)
func (r *Request) BindQueryInto(v any) error {
	values, err := r.QueryValues()
	if err != nil {
		return err
	}

	return bindFields(v, "query", func(key string) []string {
		return values[key]
	})
}

// BindHeaderInto binds the request headers into v.
//
//	var headers Headers
//	err := c.Req.BindHeaderInto(&headers)
func (r *Request) BindHeaderInto(v any) error {
	return bindFields(v, "header", r.raw.Header.Values)
}

// BindCookieInto binds the request cookies into v.
//
//	var cookies Cookies
//	err := c.Req.BindCookieInto(&cookies)
func (r *Request) BindCookieInto(v any) error {
	values := make(url.Values)
	for _, cookie := range r.raw.Cookies() {
		values.Add(cookie.Name, cookie.Value)
	}

	return bindFields(v, "cookie", func(key string) []string {
		return values[key]
	})
}

// ValidateInto binds the request body into v and validates it.
//
//	var user User
//	err := c.Req.ValidateInto(&user)
func (r *Request) ValidateInto(v any, options ...DecodeOptions) error {
	if err := r.BindInto(v, options...); err != nil {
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

// bindForm reuses the media type already parsed by BindInto.
func (r *Request) bindForm(v any, mediaType string, options FormOptions) error {
	form, err := r.form(mediaType, options)
	if err != nil {
		return err
	}

	if err := bindFields(v, "form", func(key string) []string {
		return form.Values[key]
	}); err != nil {
		return err
	}

	bindUploads(v, form.Files)
	return nil
}

// mediaType returns the parsed Content-Type of the request.
func (r *Request) mediaType() (string, error) {
	typ, _, err := mime.ParseMediaType(r.raw.Header.Get("Content-Type"))
	if err != nil {
		return "", Error{Status: http.StatusUnsupportedMediaType, Err: err}
	}

	return typ, nil
}

// bindFields binds values to exported struct fields using the given tag.
// Fields without a matching tag or input value are skipped.
func bindFields(v any, tag string, lookup func(string) []string) error {
	rv := reflect.ValueOf(v).Elem()
	t := rv.Type()

	for i := 0; i < rv.NumField(); i++ {
		f := t.Field(i)
		name := f.Tag.Get(tag)
		if !f.IsExported() || name == "" || name == "-" {
			continue
		}

		values := lookup(name)
		if len(values) == 0 {
			continue
		}

		if err := bindValue(rv.Field(i), values); err != nil {
			return bindError(fmt.Errorf("%s %q: %w", tag, name, err))
		}
	}

	return nil
}

// bindUploads attaches uploaded files to exported struct fields by form or json name.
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

// bindValue converts and assigns values to rv.
// It panics if the field type is unsupported.
func bindValue(rv reflect.Value, values []string) error {
	if rv.Kind() == reflect.Pointer {
		p := reflect.New(rv.Type().Elem())
		if err := bindValue(p.Elem(), values); err != nil {
			return err
		}
		rv.Set(p)
		return nil
	}

	if u, ok := rv.Addr().Interface().(encoding.TextUnmarshaler); ok {
		return u.UnmarshalText([]byte(values[0]))
	}

	switch rv.Kind() {
	case reflect.Slice:
		s := reflect.MakeSlice(rv.Type(), len(values), len(values))
		for i := range values {
			if err := bindValue(s.Index(i), values[i:i+1]); err != nil {
				return err
			}
		}
		rv.Set(s)

	case reflect.String:
		rv.SetString(values[0])

	case reflect.Bool:
		b, err := strconv.ParseBool(values[0])
		if err != nil {
			return err
		}
		rv.SetBool(b)

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(values[0], 10, rv.Type().Bits())
		if err != nil {
			return err
		}
		rv.SetInt(n)

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(values[0], 10, rv.Type().Bits())
		if err != nil {
			return err
		}
		rv.SetUint(n)

	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(values[0], rv.Type().Bits())
		if err != nil {
			return err
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return errors.New("non-finite number")
		}
		rv.SetFloat(f)

	default:
		panic(fmt.Sprintf("rest: unsupported binding field type %s", rv.Type()))
	}

	return nil
}

// bindError marks malformed input while preserving decoder and transport failures.
func bindError(err error) error {
	if _, ok := errors.AsType[*json.InvalidUnmarshalError](err); ok {
		return err
	}
	if _, ok := errors.AsType[*xml.UnsupportedTypeError](err); ok {
		return err
	}

	code := requestStatus(err, http.StatusBadRequest)
	if code == http.StatusInternalServerError {
		return err
	}

	return Error{Status: code, Err: err}
}
