package rest

import (
	"encoding"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
)

// bindValues adapts url-encoded values to the struct mapper.
func bindValues(v any, tag string, values url.Values) error {
	return bindFields(v, tag, func(name string) []string {
		return values[name]
	})
}

// bindUploads fills *Upload and []*Upload fields from multipart file parts. The
// field's form tag names the part, defaulting to the json tag.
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

// bindFields binds each exported field tagged with tag using lookup. The caller
// passes a pointer to a struct; unsupported targets and field types are
// programming errors and panic.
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

// bindValue converts text values into an addressable rv. values is non-empty at
// every call: bindFields supplies request values and the slice case supplies one
// value per element. Unsupported field kinds are programming errors.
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

// bindError maps decoder, size, and network failures to framework HTTP errors in
// precedence order. Invalid decoder targets remain programming errors.
func bindError(err error) error {
	var (
		invalidJSON *json.InvalidUnmarshalError
		invalidXML  *xml.UnsupportedTypeError
		maxBytesErr *http.MaxBytesError
		netErr      net.Error
	)

	switch {
	case errors.As(err, &invalidJSON),
		errors.As(err, &invalidXML):
		return err

	case errors.As(err, &maxBytesErr),
		errors.Is(err, ErrTooManyFields),
		errors.Is(err, ErrTooManyFiles),
		errors.Is(err, ErrUploadsTooLarge):
		return &httpError{code: http.StatusRequestEntityTooLarge, err: err}

	case errors.As(err, &netErr):
		if netErr.Timeout() {
			return &httpError{code: http.StatusRequestTimeout, err: err}
		}
		return err

	default:
		return &httpError{code: http.StatusBadRequest, err: err}
	}
}
