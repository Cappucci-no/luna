package validation

import (
	"reflect"
	"strconv"
	"strings"
)

// Kind classifies a field for message selection and size rules.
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

// Field is the read-only view of one value a rule inspects: its path, bound
// value, whether it is present, and its kind. Rules never see the owning struct,
// so a rule such as Required is reusable across every form.
type Field struct {
	// Path is the dotted location used in error keys, such as "items.0.email".
	Path string
	// Value is the bound Go value. It is nil when the field is absent.
	Value any
	// Present reports whether the field carries a non-blank value.
	Present bool

	typ     reflect.Type
	kind    Kind
	label   string
	index   int
	hasPos  bool
	resolve func(path string) (any, bool)
}

// Kind reports the classified type of the field.
func (f Field) Kind() Kind { return f.kind }

// String returns the field as a string when it is a string value.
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

// Numeric returns the field as a float64 when it is a number.
func (f Field) Numeric() (float64, bool) { return numericValue(f.Value) }

// Int returns the field as an int64 when it is an integer.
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

// Len returns the item count for a slice, array, or map, or the rune count for
// a string.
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

// Label returns the display name used for :attribute, defaulting to the path in
// lowercase words so last_name reads "last name".
func (f Field) Label() string {
	if f.label != "" {
		return f.label
	}
	return defaultLabel(f.Path)
}

// Fail returns a *Failure for this field.
func (f Field) Fail(rule, message string, replace map[string]string) error {
	return &Failure{Rule: rule, Message: message, Replace: replace}
}

// Other returns the field at path, for rules that compare two fields.
func (f Field) Other(path string) Field {
	if f.resolve == nil {
		return Field{Path: path}
	}
	value, present := f.resolve(path)
	other := Field{Path: path, Value: value, Present: present && !isBlank(value)}
	other.kind = kindOfValue(value)
	return other
}

// Position returns the 0-based index and 1-based position within a list.
func (f Field) Position() (index, position string, ok bool) {
	if !f.hasPos {
		return "", "", false
	}
	return strconv.Itoa(f.index), strconv.Itoa(f.index + 1), true
}

// File returns the field as an uploaded File when its value implements File.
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

func kindOfValue(value any) Kind {
	if value == nil {
		return KindInvalid
	}
	return kindOfType(reflect.TypeOf(value))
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

// isBlank follows Laravel's blank(): nil, an empty or whitespace-only string, or
// a zero-length slice, array, or map. Zero and false are not blank on scalars,
// but a nil pointer is blank.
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

// defaultLabel renders a path as lowercase words: last_name and lastName read
// "last name". A path into a list stays as written, as in Laravel.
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

// Sometimes marks a field as validated only when it is present in the submitted
// input, so PATCH-style partial updates skip rules for omitted fields:
//
//	type UpdateUser struct {
//		Name validation.Sometimes[string] `json:"name"`
//	}
//
// When the request omits the field, its rules are skipped. When it sends the
// field, even with an empty string, rules run and Required still fails on a
// blank value.
type Sometimes[T any] struct {
	// Value is the decoded field value and is meaningful only when Present.
	Value T
	// Present reports whether the field appeared in the input.
	Present bool
}

// Get returns the value and whether it was present.
func (s Sometimes[T]) Get() (T, bool) { return s.Value, s.Present }
