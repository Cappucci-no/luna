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
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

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

func (r *Request) Validate[T any]() (T, error) {
	return bindAs[T](r.ValidateInto)
}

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

func (r *Request) BindJSONInto(v any) error {
	dec := json.NewDecoder(r.Body())
	if r.disallowUnknownJSONFields {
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

func (r *Request) BindPathInto(v any) error {
	return bindFields(v, "path", func(name string) []string {
		if value := r.Param(name); value != "" {
			return []string{value}
		}
		return nil
	})
}

func (r *Request) BindQueryInto(v any) error {
	values, err := r.QueryValues()
	if err != nil {
		return err
	}
	return bindValues(v, "query", values)
}

func (r *Request) BindHeaderInto(v any) error {
	return bindFields(v, "header", r.raw.Header.Values)
}

func (r *Request) BindCookieInto(v any) error {
	values := make(url.Values)
	for _, cookie := range r.raw.Cookies() {
		values.Add(cookie.Name, cookie.Value)
	}

	return bindValues(v, "cookie", values)
}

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

func (r *Request) mediaType() (string, error) {
	typ, _, err := mime.ParseMediaType(r.raw.Header.Get("Content-Type"))
	if err != nil {
		return "", &httpError{code: http.StatusUnsupportedMediaType, err: err}
	}
	return typ, nil
}

func bindAs[T any](bind func(any) error) (T, error) {
	var v T
	if err := bind(&v); err != nil {
		var zero T
		return zero, err
	}
	return v, nil
}

func bindValues(v any, tag string, values url.Values) error {
	return bindFields(v, tag, func(name string) []string {
		return values[name]
	})
}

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
