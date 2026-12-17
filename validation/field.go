package validation

import (
	"reflect"
	"strconv"
	"strings"
)

type Kind uint8

const (
	KindInvalid Kind = iota
	KindString
	KindNumeric
	KindArray
)

func (k Kind) messageKey() string {
	switch k {
	case KindNumeric:
		return "numeric"
	case KindArray:
		return "array"
	default:
		return "string"
	}
}

type Field struct {
	Path string

	Value any

	Present bool

	typ     reflect.Type
	kind    Kind
	label   string
	index   int
	hasPos  bool
	resolve func(path string) (any, bool)
}

func (f Field) Kind() Kind { return f.kind }

func (f Field) String() (string, bool) {
	if text, ok := f.Value.(string); ok {
		return text, true
	}
	if f.Value != nil {
		if rv := reflect.ValueOf(f.Value); rv.Kind() == reflect.String {
			return rv.String(), true
		}
	}
	return "", false
}

func (f Field) Numeric() (float64, bool) { return numericValue(f.Value) }

func (f Field) Int() (int64, bool) {
	if f.Value == nil {
		return 0, false
	}
	rv := reflect.ValueOf(f.Value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint()), true
	}
	return 0, false
}

func (f Field) Len() (int, bool) {
	if f.Value == nil {
		return 0, false
	}
	rv := reflect.ValueOf(f.Value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len(), true
	case reflect.String:
		return len([]rune(rv.String())), true
	}
	return 0, false
}

func (f Field) Label() string {
	if f.label != "" {
		return f.label
	}
	return defaultLabel(f.Path)
}

func (f Field) Fail(rule, message string, replace map[string]string) error {
	return &Failure{Rule: rule, Message: message, Replace: replace}
}

func (f Field) Other(path string) Field {
	if f.resolve == nil {
		return Field{Path: path}
	}
	value, present := f.resolve(path)
	other := Field{Path: path, Value: value, Present: present && !isBlank(value)}
	other.kind = kindOfType(reflect.TypeOf(value))
	return other
}

func (f Field) Position() (index, position string, ok bool) {
	if !f.hasPos {
		return "", "", false
	}
	return strconv.Itoa(f.index), strconv.Itoa(f.index + 1), true
}

func (f Field) File() (File, bool) {
	file, ok := f.Value.(File)
	return file, ok
}

func kindOfType(t reflect.Type) Kind {
	if t == nil {
		return KindInvalid
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return KindNumeric
	case reflect.Slice, reflect.Array, reflect.Map:
		return KindArray
	case reflect.String:
		return KindString
	}
	return KindString
}

func numericValue(value any) (float64, bool) {
	if value == nil {
		return 0, false
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint()), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	}
	return 0, false
}

func isBlank(value any) bool {
	if value == nil {
		return true
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return true
		}
		return isBlank(rv.Elem().Interface())
	case reflect.String:
		return strings.TrimSpace(rv.String()) == ""
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len() == 0
	}
	return false
}

func defaultLabel(path string) string {
	segments := strings.Split(path, ".")
	for _, s := range segments {
		if isIndex(s) {
			return path
		}
	}
	var b strings.Builder
	for i, r := range path {
		if i > 0 && 'A' <= r && r <= 'Z' {
			b.WriteByte(' ')
		}
		if r == '_' {
			r = ' '
		}
		b.WriteRune(r)
	}
	return strings.ToLower(b.String())
}

func isIndex(segment string) bool {
	if segment == "" || len(segment) > 20 {
		return false
	}
	for i := range len(segment) {
		if segment[i] < '0' || segment[i] > '9' {
			return false
		}
	}
	return true
}

type Sometimes[T any] struct {
	Value T

	Present bool
}

func (s Sometimes[T]) Get() (T, bool) { return s.Value, s.Present }
