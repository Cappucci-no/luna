package validation

import (
	"reflect"
	"strconv"
	"strings"
)

type (
	// Kind identifies the value family used to select validation messages.
	Kind uint8

	// Field describes the value and metadata passed to a validation rule.
	Field struct {
		Path    string
		Value   any
		Present bool

		typ     reflect.Type
		kind    Kind
		label   string
		index   int
		hasPos  bool
		resolve func(path string) (any, bool)
	}

	// Sometimes holds a value together with its presence flag.
	Sometimes[T any] struct {
		Value   T
		Present bool
	}
)

const (
	// KindInvalid marks an unrecognized field kind.
	KindInvalid Kind = iota
	// KindString marks string values.
	KindString
	// KindNumeric marks numeric values.
	KindNumeric
	// KindArray marks slice, array, and map values.
	KindArray
)

// Kind returns the field value's kind.
func (f Field) Kind() Kind {
	return f.kind
}

// String returns the field value as a string when its underlying type is string.
//
//	text, ok := field.String()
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

// Numeric returns the field value as a float64 when it is numeric.
//
//	number, ok := field.Numeric()
func (f Field) Numeric() (float64, bool) {
	return numericValue(f.Value)
}

// Int returns the field value as an int64 when it is an integer.
//
//	number, ok := field.Int()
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

// Len returns a string's length in runes or a collection's length in elements.
//
//	length, ok := field.Len()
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

// Label returns the configured label, or derives one from Path.
//
//	label := field.Label()
func (f Field) Label() string {
	if f.label != "" {
		return f.label
	}

	return defaultLabel(f.Path)
}

// Fail returns a validation failure for the field.
//
//	return field.Fail("reserved", "The :attribute is reserved.", nil)
func (f Field) Fail(rule, message string, replace map[string]string) error {
	return &Failure{Rule: rule, Message: message, Replace: replace}
}

// Other returns the field at path from the same input.
//
//	other := field.Other("password")
func (f Field) Other(path string) Field {
	if f.resolve == nil {
		return Field{Path: path}
	}
	value, present := f.resolve(path)
	other := Field{Path: path, Value: value, Present: present && !isBlank(value)}
	other.kind = kindOfType(reflect.TypeOf(value))

	return other
}

// Position returns the zero-based index, one-based position, and whether the field is indexed.
//
//	index, position, ok := field.Position()
func (f Field) Position() (index, position string, ok bool) {
	if !f.hasPos {
		return "", "", false
	}

	return strconv.Itoa(f.index), strconv.Itoa(f.index + 1), true
}

// File returns the field value as an upload when it implements File.
//
//	upload, ok := field.File()
func (f Field) File() (File, bool) {
	file, ok := f.Value.(File)
	return file, ok
}

// Get returns the value and whether it is present.
//
//	value, ok := sometimes.Get()
func (s Sometimes[T]) Get() (T, bool) {
	return s.Value, s.Present
}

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

// kindOfType classifies a type for message selection, defaulting unrecognized types to strings.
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

// isBlank treats nil, whitespace-only strings, and empty collections as absent.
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

// defaultLabel preserves indexed paths and converts camelCase and snake_case into lowercase words.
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
