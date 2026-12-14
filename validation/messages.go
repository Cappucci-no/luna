package validation

import (
	"cmp"
	"strings"
)

func (r *run) message(field Field, failure *Failure) string {
	text := cmp.Or(failure.Message, defaultMessage(failure.Rule, field.Kind()))
	if !strings.ContainsRune(text, ':') {
		return text
	}
	index, position, hasPos := field.Position()
	return replaceMessage(text, field.Label(), index, position, hasPos, failure.Replace)
}

// replaceMessage fills each :name placeholder in text. Built-in placeholders are
// :attribute (and its capitalizations), :index, and :position; extra values from
// Failure.Replace override them on equal or longer names. Replacement values are
// never re-scanned.
func replaceMessage(text, label, index, position string, hasPos bool, extra map[string]string) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(text); {
		colon := strings.IndexByte(text[i:], ':')
		if colon < 0 {
			break
		}
		pos := i + colon
		rest := text[pos+1:]
		bestLen := -1
		var bestVal string

		if strings.HasPrefix(rest, "attribute") {
			bestLen, bestVal = 9, label
		} else if strings.HasPrefix(rest, "Attribute") {
			bestLen, bestVal = 9, upperFirst(label)
		} else if strings.HasPrefix(rest, "ATTRIBUTE") {
			bestLen, bestVal = 9, strings.ToUpper(label)
		}
		if hasPos && bestLen < 8 {
			if strings.HasPrefix(rest, "position") {
				bestLen, bestVal = 8, position
			} else if bestLen < 5 && strings.HasPrefix(rest, "index") {
				bestLen, bestVal = 5, index
			}
		}
		for name, value := range extra {
			if len(name) >= bestLen && strings.HasPrefix(rest, name) {
				bestLen, bestVal = len(name), value
			}
		}

		if bestLen >= 0 {
			if b.Len() == 0 {
				b.Grow(len(text) + 32)
			}
			b.WriteString(text[last:pos])
			b.WriteString(bestVal)
			i = pos + 1 + bestLen
			last = i
			continue
		}
		i = pos + 1
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}

func defaultMessage(rule string, kind Kind) string {
	if text, ok := messages[rule+"."+kind.messageKey()]; ok {
		return text
	}
	if text, ok := messages[rule]; ok {
		return text
	}
	return "The :attribute field is invalid."
}

func upperFirst(text string) string {
	for i := range text {
		if i > 0 {
			return strings.ToUpper(text[:i]) + text[i:]
		}
	}
	return strings.ToUpper(text)
}

// messages holds default English validation messages keyed by rule name.
var messages = map[string]string{
	"accepted":         "The :attribute field must be accepted.",
	"after":            "The :attribute field must be a date after :date.",
	"after_or_equal":   "The :attribute field must be a date after or equal to :date.",
	"after_today":      "The :attribute field must be a date after today.",
	"alpha":            "The :attribute field must only contain letters.",
	"alpha_dash":       "The :attribute field must only contain letters, numbers, dashes, and underscores.",
	"alpha_num":        "The :attribute field must only contain letters and numbers.",
	"array":            "The :attribute field must be an array.",
	"before":           "The :attribute field must be a date before :date.",
	"before_or_equal":  "The :attribute field must be a date before or equal to :date.",
	"before_today":     "The :attribute field must be a date before today.",
	"between.array":    "The :attribute field must have between :min and :max items.",
	"between.numeric":  "The :attribute field must be between :min and :max.",
	"between.string":   "The :attribute field must be between :min and :max characters.",
	"confirmed":        "The :attribute field confirmation does not match.",
	"date":             "The :attribute field must be a valid date.",
	"date_equals":      "The :attribute field must be a date equal to :date.",
	"date_format":      "The :attribute field must match the format :format.",
	"declined":         "The :attribute field must be declined.",
	"digits":           "The :attribute field must be :digits digits.",
	"different":        "The :attribute field and :other must be different.",
	"distinct":         "The :attribute field has a duplicate value.",
	"email":            "The :attribute field must be a valid email address.",
	"ends_with":        "The :attribute field must end with one of the following: :values.",
	"extensions":       "The :attribute field must have one of the following extensions: :values.",
	"file":             "The :attribute field must be a file.",
	"filled":           "The :attribute field must have a value.",
	"image":            "The :attribute field must be an image.",
	"in":               "The selected :attribute is invalid.",
	"integer":          "The :attribute field must be an integer.",
	"lowercase":        "The :attribute field must be lowercase.",
	"max.array":        "The :attribute field must not have more than :max items.",
	"max.numeric":      "The :attribute field must not be greater than :max.",
	"max.string":       "The :attribute field must not be greater than :max characters.",
	"mimes":            "The :attribute field must be a file of type: :values.",
	"min.array":        "The :attribute field must have at least :min items.",
	"min.numeric":      "The :attribute field must be at least :min.",
	"min.string":       "The :attribute field must be at least :min characters.",
	"not_in":           "The selected :attribute is invalid.",
	"not_regex":        "The :attribute field format is invalid.",
	"numeric":          "The :attribute field must be a number.",
	"password.letters": "The :attribute field must contain at least one letter.",
	"password.mixed":   "The :attribute field must contain at least one uppercase and one lowercase letter.",
	"password.numbers": "The :attribute field must contain at least one number.",
	"password.symbols": "The :attribute field must contain at least one symbol.",
	"present":          "The :attribute field must be present.",
	"regex":            "The :attribute field format is invalid.",
	"required":         "The :attribute field is required.",
	"same":             "The :attribute field must match :other.",
	"size.array":       "The :attribute field must contain :size items.",
	"size.numeric":     "The :attribute field must be :size.",
	"size.string":      "The :attribute field must be :size characters.",
	"starts_with":      "The :attribute field must start with one of the following: :values.",
	"string":           "The :attribute field must be a string.",
	"today_or_after":   "The :attribute field must be a date after or equal to today.",
	"today_or_before":  "The :attribute field must be a date before or equal to today.",
	"timezone":         "The :attribute field must be a valid timezone.",
	"uppercase":        "The :attribute field must be uppercase.",
	"url":              "The :attribute field must be a valid URL.",
}
