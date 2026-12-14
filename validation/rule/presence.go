package rule

import (
	"strconv"

	"github.com/Cappucci-no/luna/validation"
)

// Required fails when the field is missing, null, or blank.
var Required = Check{name: "required", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
	return f.Present, nil
}}

// Present fails when the field is missing, but accepts null and blank values.
var Present = Check{name: "present", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
	return f.Present, nil
}}

// Filled fails when the field is missing or blank, but accepts any present,
// non-blank value including false and 0.
var Filled = Check{name: "filled", fail: func(f validation.Field) (bool, map[string]string) {
	return f.Present, nil
}}

// Accepted passes for true, "yes", "on", "1", or 1.
var Accepted = Check{name: "accepted", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
	switch v := f.Value.(type) {
	case bool:
		return v, nil
	case string:
		return truthy(v), nil
	}
	if n, ok := f.Numeric(); ok {
		return n == 1, nil
	}
	return false, nil
}}

// Declined passes for false, "no", "off", "0", or 0.
var Declined = Check{name: "declined", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
	switch v := f.Value.(type) {
	case bool:
		return !v, nil
	case string:
		return falsy(v), nil
	}
	if n, ok := f.Numeric(); ok {
		return n == 0, nil
	}
	return false, nil
}}

func truthy(text string) bool {
	switch text {
	case "yes", "on", "1", "true":
		return true
	}
	return false
}

func falsy(text string) bool {
	switch text {
	case "no", "off", "0", "false":
		return true
	}
	return false
}

func replaceBound(name string, value any) map[string]string {
	return map[string]string{name: formatNumber(value)}
}

func formatNumber(value any) string {
	switch v := value.(type) {
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	default:
		return ""
	}
}
