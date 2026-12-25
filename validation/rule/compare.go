package rule

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

// Distinct requires every element of a slice or array to have a unique string form.
var Distinct = Check{name: "distinct", fail: func(f validation.Field) (bool, map[string]string) {
	if f.Kind() != validation.KindArray {
		return true, nil
	}
	values, ok := sliceValues(f.Value)
	if !ok {
		return true, nil
	}
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		key := fmt.Sprint(v)
		if _, dup := seen[key]; dup {
			return false, nil
		}
		seen[key] = struct{}{}
	}
	return true, nil
}}

// In requires the field value to equal one of the values when formatted as text.
//
//	rule.Field(&f.Status, rule.In("draft", "published"))
func In(values ...any) validation.Rule {
	set := make([]string, len(values))
	for i, v := range values {
		set[i] = fmt.Sprint(v)
	}
	return Check{name: "in", fail: func(f validation.Field) (bool, map[string]string) {
		text := fmt.Sprint(f.Value)
		if slices.Contains(set, text) {
			return true, nil
		}
		return false, map[string]string{"values": strings.Join(set, ", ")}
	}}
}

// NotIn requires the field value to differ from every given value as text.
//
//	rule.Field(&f.Name, rule.NotIn("admin", "root"))
func NotIn(values ...any) validation.Rule {
	set := make([]string, len(values))
	for i, v := range values {
		set[i] = fmt.Sprint(v)
	}
	return Check{name: "not_in", fail: func(f validation.Field) (bool, map[string]string) {
		return !slices.Contains(set, fmt.Sprint(f.Value)), nil
	}}
}

// Same requires the field value to equal the referenced field's value as text.
// It panics if used outside validation.For.
//
//	rule.Field(&f.Confirm, rule.Same(&f.Password))
func Same[T any](other *T) validation.Rule {
	return Check{
		name:     "same",
		otherPtr: other,
		passesRef: func(f validation.Field, otherPath string) bool {
			return fmt.Sprint(f.Value) == fmt.Sprint(f.Other(otherPath).Value)
		},
		replaceRef: func(f validation.Field, otherPath string) map[string]string {
			return map[string]string{"other": f.Other(otherPath).Label()}
		},
	}
}

// Different requires the field value to differ from the referenced field as text.
// It panics if used outside validation.For.
//
//	rule.Field(&f.Backup, rule.Different(&f.Primary))
func Different[T any](other *T) validation.Rule {
	return Check{
		name:     "different",
		otherPtr: other,
		passesRef: func(f validation.Field, otherPath string) bool {
			return fmt.Sprint(f.Value) != fmt.Sprint(f.Other(otherPath).Value)
		},
		replaceRef: func(f validation.Field, otherPath string) map[string]string {
			return map[string]string{"other": f.Other(otherPath).Label()}
		},
	}
}

// Confirmed requires the field value to match the field at path + "_confirmation" as text.
//
//	rule.Field(&f.Password, rule.Confirmed())
func Confirmed() validation.Rule {
	return Check{name: "confirmed", fail: func(f validation.Field) (bool, map[string]string) {
		return fmt.Sprint(f.Value) == fmt.Sprint(f.Other(f.Path+"_confirmation").Value), nil
	}}
}

// sliceValues converts a slice or array to []any and reports false for other values.
func sliceValues(value any) ([]any, bool) {
	if value == nil {
		return nil, false
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}
