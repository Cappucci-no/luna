package rule

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/Cappucci-no/luna/validation"
)

// In requires the value to be one of values.
func In(values ...any) validation.Rule {
	set := make([]string, len(values))
	for i, v := range values {
		set[i] = fmt.Sprint(v)
	}
	return Check{name: "in", fail: func(f validation.Field) (bool, map[string]string) {
		text := fmt.Sprint(f.Value)
		if containsString(set, text) {
			return true, nil
		}
		return false, map[string]string{"values": strings.Join(set, ", ")}
	}}
}

// NotIn requires the value not to be one of values.
func NotIn(values ...any) validation.Rule {
	set := make([]string, len(values))
	for i, v := range values {
		set[i] = fmt.Sprint(v)
	}
	return Check{name: "not_in", fail: func(f validation.Field) (bool, map[string]string) {
		return !containsString(set, fmt.Sprint(f.Value)), nil
	}}
}

// Same requires the field to equal the sibling field pointed to by other.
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

// Different requires the field to differ from the sibling field pointed to by
// other.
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

// Confirmed requires a field named "<field>_confirmation" to equal the field.
func Confirmed() validation.Rule {
	return Check{name: "confirmed", fail: func(f validation.Field) (bool, map[string]string) {
		return fmt.Sprint(f.Value) == fmt.Sprint(f.Other(f.Path+"_confirmation").Value), nil
	}}
}

// Distinct requires all values in a slice field to be unique.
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

func containsString(set []string, text string) bool {
	for _, v := range set {
		if v == text {
			return true
		}
	}
	return false
}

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
