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
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

// bindError maps decoder, size, and network failures to framework HTTP errors.
func bindError(err error) error {
	var invalidJSON *json.InvalidUnmarshalError
	var invalidXML *xml.UnsupportedTypeError

	if errors.As(err, &invalidJSON) || errors.As(err, &invalidXML) {
		return err
	}

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return &httpError{code: http.StatusRequestEntityTooLarge, cause: err}
	}

	if errors.Is(err, ErrTooManyFields) || errors.Is(err, ErrTooManyFiles) || errors.Is(err, ErrUploadsTooLarge) {
		return &httpError{code: http.StatusRequestEntityTooLarge, cause: err}
	}

	var network net.Error
	if errors.As(err, &network) {
		if network.Timeout() {
			return &httpError{code: http.StatusRequestTimeout, cause: err}
		}

		return err
	}

	return &httpError{code: http.StatusBadRequest, cause: err}
}

// contentType returns the parsed media type of the request body.
func (r *Request) contentType() (string, error) {
	value, _, err := mime.ParseMediaType(r.raw.Header.Get("Content-Type"))
	if err != nil {
		return "", &httpError{code: http.StatusUnsupportedMediaType, cause: err}
	}

	return value, nil
}

// bindAs is the single implementation behind the generic Bind methods. It allocates T,
// hands its address to the matching *Into method, and returns the value or the
// zero T alongside the error.
func bindAs[T any](bind func(any) error) (T, error) {
	var v T
	err := bind(&v)

	return v, err
}

// BindInto binds the body according to Content-Type. It never merges query or
// path parameters. Body decoders should be called once per request.
func (r *Request) BindInto(v any) error {
	contentType, err := r.contentType()
	if err != nil {
		return err
	}

	switch {
	case contentType == "application/json", strings.HasSuffix(contentType, "+json"):
		return r.BindJSONInto(v)
	case contentType == "application/xml", contentType == "text/xml",
		strings.HasSuffix(contentType, "+xml"):
		return r.BindXMLInto(v)
	case contentType == "application/x-www-form-urlencoded", contentType == "multipart/form-data":
		return r.BindFormInto(v)
	default:
		return errUnsupportedMediaType
	}
}

// BindJSONInto decodes exactly one JSON value using encoding/json semantics.
func (r *Request) BindJSONInto(v any) error {
	decoder := json.NewDecoder(r.Body())
	if r.deps.settings.disallowUnknownJSONFields {
		decoder.DisallowUnknownFields()
	}

	if err := decoder.Decode(v); err != nil {
		return bindError(err)
	}

	var extra any
	err := decoder.Decode(&extra)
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
	decoder := xml.NewDecoder(r.Body())
	if err := decoder.Decode(v); err != nil {
		return bindError(err)
	}

	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}

		if err != nil {
			return bindError(err)
		}

		switch value := token.(type) {
		case xml.CharData:
			if len(bytes.TrimSpace(value)) == 0 {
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

	return bindUploads(v, form.Files)
}

// BindQueryInto binds query parameters into v by their query tag.
func (r *Request) BindQueryInto(v any) error {
	values, err := r.QueryValues()
	if err != nil {
		return err
	}

	return bindValues(v, "query", values)
}

// BindPathInto binds path parameters into v by their path tag.
func (r *Request) BindPathInto(v any) error {
	return bindFields(v, "path", func(name string) []string {
		if value := r.Param(name); value != "" {
			return []string{value}
		}

		return nil
	})
}

// BindHeaderInto binds request headers into v by their header tag.
func (r *Request) BindHeaderInto(v any) error {
	return bindFields(v, "header", r.raw.Header.Values)
}

// BindCookieInto binds request cookies into v by their cookie tag.
func (r *Request) BindCookieInto(v any) error {
	values := make(url.Values)
	for _, cookie := range r.raw.Cookies() {
		values.Add(cookie.Name, cookie.Value)
	}

	return bindValues(v, "cookie", values)
}

// The generic methods return the bound value directly. T is normally a struct
// type; use the matching *Into method to bind into an existing object, prefill
// defaults, or bind the same value from several sources.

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

func (r *Request) BindQuery[T any]() (T, error) {
	return bindAs[T](r.BindQueryInto)
}

func (r *Request) BindPath[T any]() (T, error) {
	return bindAs[T](r.BindPathInto)
}

func (r *Request) BindHeader[T any]() (T, error) {
	return bindAs[T](r.BindHeaderInto)
}

func (r *Request) BindCookie[T any]() (T, error) {
	return bindAs[T](r.BindCookieInto)
}

// form parses and caches the request form through net/http.
func (r *Request) form() (Form, error) {
	if r.formState.done {
		return r.formBody, r.formState.err
	}

	r.formState.done = true

	contentType, err := r.contentType()
	if err != nil {
		r.formState.err = err
		return r.formBody, r.formState.err
	}

	switch contentType {
	case "application/x-www-form-urlencoded", "multipart/form-data":
	default:
		r.formState.err = errUnsupportedMediaType
		return r.formBody, r.formState.err
	}

	r.armReadDeadline()

	r.formBody, r.formState.err = parseForm(r.raw, r.deps.settings.multipartMemory, r.limits)
	if r.formState.err != nil {
		r.formState.err = bindError(r.formState.err)
	}

	return r.formBody, r.formState.err
}

// FormValue reads a body field, excluding query parameters.
func (r *Request) FormValue(name string) (string, error) {
	form, err := r.form()
	if err != nil {
		return "", err
	}

	return form.Values.Get(name), nil
}

// FormFile opens an upload. The caller must close the returned file.
func (r *Request) FormFile(name string) (multipart.File, *multipart.FileHeader, error) {
	form, err := r.form()
	if err != nil {
		return nil, nil, err
	}

	files := form.Files[name]
	if len(files) == 0 {
		return nil, nil, &httpError{code: http.StatusBadRequest, cause: http.ErrMissingFile}
	}

	file, err := files[0].Open()
	if err != nil {
		return nil, nil, bindError(err)
	}

	return file, files[0], nil
}

// bindValues binds each field tagged with tag from values.
func bindValues(v any, tag string, values url.Values) error {
	return bindFields(v, tag, func(name string) []string {
		return values[name]
	})
}

// bindUploads fills *Upload and []*Upload fields from multipart file parts. The
// field's form tag names the part, defaulting to the json tag.
func bindUploads(v any, files map[string][]*multipart.FileHeader) error {
	rv := reflect.ValueOf(v).Elem()
	typ := rv.Type()

	for i := 0; i < rv.NumField(); i++ {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}

		name := f.Tag.Get("form")
		if name == "" {
			name = strings.Split(f.Tag.Get("json"), ",")[0]
		}

		if name == "" || name == "-" {
			continue
		}

		headers := files[name]
		if len(headers) == 0 {
			continue
		}

		target := rv.Field(i)
		if !target.CanSet() {
			continue
		}

		switch target.Type() {
		case reflect.TypeFor[*Upload]():
			target.Set(reflect.ValueOf(NewUpload(headers[0])))
		case reflect.TypeFor[[]*Upload]():
			uploads := make([]*Upload, len(headers))
			for j, header := range headers {
				uploads[j] = NewUpload(header)
			}

			target.Set(reflect.ValueOf(uploads))
		}
	}

	return nil
}

// bindFields binds each exported field tagged with tag using lookup. Unsupported
// field types are programmer errors, not malformed client input.
func bindFields(v any, tag string, lookup func(string) []string) error {
	rv := reflect.ValueOf(v).Elem()
	typ := rv.Type()

	for i := 0; i < rv.NumField(); i++ {
		f := typ.Field(i)
		name := f.Tag.Get(tag)
		if !f.IsExported() || name == "" || name == "-" {
			continue
		}

		values := lookup(name)
		if len(values) == 0 {
			continue
		}

		if err := bindField(rv.Field(i), values); err != nil {
			return bindError(fmt.Errorf("%s %q: %w", tag, name, err))
		}
	}

	return nil
}

// bindField converts the first text value into rv, honoring pointers, slices and
// encoding.TextUnmarshaler.
func bindField(rv reflect.Value, values []string) error {
	if rv.Kind() == reflect.Pointer {
		pointer := reflect.New(rv.Type().Elem())
		if err := bindField(pointer.Elem(), values); err != nil {
			return err
		}

		rv.Set(pointer)

		return nil
	}

	if decoder, ok := rv.Addr().Interface().(encoding.TextUnmarshaler); ok {
		return decoder.UnmarshalText([]byte(values[0]))
	}

	if rv.Kind() == reflect.Slice {
		return bindSlice(rv, values)
	}

	return bindScalar(rv, values[0])
}

// bindSlice converts every text value into a new slice stored in rv.
func bindSlice(rv reflect.Value, values []string) error {
	result := reflect.MakeSlice(rv.Type(), len(values), len(values))
	for i, text := range values {
		if err := bindField(result.Index(i), []string{text}); err != nil {
			return err
		}
	}

	rv.Set(result)

	return nil
}

// bindScalar converts one text value into a scalar field.
func bindScalar(rv reflect.Value, text string) error {
	switch rv.Kind() {
	case reflect.String:
		rv.SetString(text)
	case reflect.Bool:
		result, err := strconv.ParseBool(text)
		if err != nil {
			return err
		}

		rv.SetBool(result)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		result, err := strconv.ParseInt(text, 10, rv.Type().Bits())
		if err != nil {
			return err
		}

		rv.SetInt(result)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		result, err := strconv.ParseUint(text, 10, rv.Type().Bits())
		if err != nil {
			return err
		}

		rv.SetUint(result)
	case reflect.Float32, reflect.Float64:
		result, err := strconv.ParseFloat(text, rv.Type().Bits())
		if err != nil {
			return err
		}

		if math.IsNaN(result) || math.IsInf(result, 0) {
			return errors.New("non-finite number")
		}

		rv.SetFloat(result)
	default:
		panic(fmt.Sprintf("rest: unsupported binding field type %s", rv.Type()))
	}

	return nil
}

// ValidateInto binds the request body into dst and then validates it with dst's
// Rules method when present. A binding error is returned as-is (typically a 4xx
// HTTP error). A validation failure returns validation.Errors, which the default
// error handler renders as 422 with a {"message","errors"} body.
//
//	var input CreateUser
//	if err := c.Req.ValidateInto(&input); err != nil {
//		return err
//	}
func (r *Request) ValidateInto(v any) error {
	if err := r.BindInto(v); err != nil {
		return err
	}

	failed, err := validation.Validator{}.Validate(r.Context(), validation.Input{Target: v})
	if err != nil {
		return err
	}

	if failed.Any() {
		return failed
	}

	return nil
}

// Validate binds the request body into a new T and validates it with T's Rules
// method when present. It returns the zero value of T alongside any error.
//
//	input, err := c.Req.Validate[CreateUser]()
//	if err != nil {
//		return err
//	}
func (r *Request) Validate[T any]() (T, error) {
	return bindAs[T](r.ValidateInto)
}
