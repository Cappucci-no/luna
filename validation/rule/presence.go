package rule

import (
	"strconv"

	"github.com/Cappucci-no/luna/validation"
)

var (
	// Required requires the field to be present with a non-blank value.
	Required = Check{name: "required", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
		return f.Present, nil
	}}

	// Present requires the field to be present with a non-blank value.
	Present = Check{name: "present", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
		return f.Present, nil
	}}

	// Filled accepts present values; the validator skips absent or blank fields before it runs.
	Filled = Check{name: "filled", fail: func(f validation.Field) (bool, map[string]string) {
		return f.Present, nil
	}}

	// Accepted requires true, numeric 1, or the text "yes", "on", "1", or "true".
	Accepted = Check{name: "accepted", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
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

	// Declined requires false, numeric 0, or the text "no", "off", "0", or "false".
	Declined = Check{name: "declined", implicit: true, fail: func(f validation.Field) (bool, map[string]string) {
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
)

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
