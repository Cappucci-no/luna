package rule

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Cappucci-no/luna/validation"
)

var (
	// Date requires a valid YYYY-MM-DD date or a time.Time at 00:00:00.
	Date = Check{name: "date", passes: func(f validation.Field) bool {
		_, ok := calendar(f.Value)
		return ok
	}}

	// DateTime requires an RFC 3339 timestamp or a time.Time value.
	DateTime = Check{name: "date", passes: func(f validation.Field) bool {
		_, ok := instant(f.Value)
		return ok
	}}

	// Timezone requires a non-empty, loadable time zone name other than Local.
	Timezone = Check{name: "timezone", passes: func(f validation.Field) bool {
		name, ok := f.String()
		if !ok || name == "" || name == "Local" {
			return false
		}
		_, err := time.LoadLocation(name)
		return err == nil
	}}

	// AfterToday requires the field date to be later than today's UTC date.
	AfterToday = today("after_today", func(order int) bool { return order > 0 })

	// TodayOrAfter requires the field date to be on or after today's UTC date.
	TodayOrAfter = today("today_or_after", func(order int) bool { return order >= 0 })

	// BeforeToday requires the field date to be earlier than today's UTC date.
	BeforeToday = today("before_today", func(order int) bool { return order < 0 })

	// TodayOrBefore requires the field date to be on or before today's UTC date.
	TodayOrBefore = today("today_or_before", func(order int) bool { return order <= 0 })
)

// DateFormat requires the text to parse with one of layouts and format back unchanged.
//
//	rule.Field(&f.Start, rule.DateFormat("02/01/2006"))
func DateFormat(layouts ...string) Check {
	return Check{
		name: "date_format",
		passes: func(f validation.Field) bool {
			text, ok := f.String()
			if !ok {
				return false
			}
			for _, layout := range layouts {
				if t, err := time.Parse(layout, text); err == nil && t.Format(layout) == text {
					return true
				}
			}
			return false
		},
		replace: map[string]string{"format": strings.Join(layouts, ", ")},
	}
}

// After requires the field date to be later than other.
// other may be a time.Time or a pointer to another date field; both values must use the same form.
// It panics if other is zero or not a usable field pointer.
//
//	rule.Field(&f.End, rule.After(&f.Start))
func After(other any) Check { return dated("after", other, func(o int) bool { return o > 0 }) }

// AfterOrEqual requires the field date to be later than or equal to other.
// It panics if other is zero or not a usable field pointer.
//
//	rule.Field(&f.End, rule.AfterOrEqual(&f.Start))
func AfterOrEqual(other any) Check {
	return dated("after_or_equal", other, func(o int) bool { return o >= 0 })
}

// Before requires the field date to be earlier than other.
// It panics if other is zero or not a usable field pointer.
//
//	rule.Field(&f.Start, rule.Before(&f.End))
func Before(other any) Check { return dated("before", other, func(o int) bool { return o < 0 }) }

// BeforeOrEqual requires the field date to be earlier than or equal to other.
// It panics if other is zero or not a usable field pointer.
//
//	rule.Field(&f.Start, rule.BeforeOrEqual(&f.End))
func BeforeOrEqual(other any) Check {
	return dated("before_or_equal", other, func(o int) bool { return o <= 0 })
}

// DateEquals requires the field date to equal other in the same calendar or timestamp form.
// It panics if other is zero or not a usable field pointer.
//
//	rule.Field(&f.End, rule.DateEquals(&f.Start))
func DateEquals(other any) Check {
	return dated("date_equals", other, func(o int) bool { return o == 0 })
}

// moment records whether a date value is a calendar date or an instant.
type moment struct {
	t       time.Time
	instant bool
}

// parseMoment prefers calendar dates and falls back to timestamps.
func parseMoment(value any) (moment, bool) {
	if t, ok := calendar(value); ok {
		return moment{t: t}, true
	}
	t, ok := instant(value)
	return moment{t: t, instant: true}, ok
}

// dated builds a date comparison against a fixed time.Time or a referenced field.
func dated(name string, other any, passes func(order int) bool) Check {
	if fixed, ok := other.(time.Time); ok {
		if fixed.IsZero() {
			panic(fmt.Sprintf("validation: rule.%s requires a non-zero time.Time", name))
		}
		limit := moment{t: fixed, instant: true}
		return Check{
			name: name,
			passes: func(f validation.Field) bool {
				value, ok := parseMoment(f.Value)
				return ok && limit.instant == value.instant && passes(value.t.Compare(limit.t))
			},
			replace: map[string]string{"date": fixed.Format(time.RFC3339), "other": fixed.Format(time.RFC3339)},
		}
	}
	rv := reflect.ValueOf(other)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		panic(fmt.Sprintf("validation: rule.%s takes a field pointer or time.Time, not %T", name, other))
	}
	return Check{
		name:     name,
		otherPtr: other,
		passesRef: func(f validation.Field, otherPath string) bool {
			value, ok := parseMoment(f.Value)
			limit, otherOK := parseMoment(f.Other(otherPath).Value)
			return ok && otherOK && limit.instant == value.instant && passes(value.t.Compare(limit.t))
		},
		replaceRef: func(f validation.Field, otherPath string) map[string]string {
			label := f.Other(otherPath).Label()
			return map[string]string{"date": label, "other": label}
		},
	}
}

// today builds a UTC calendar-date comparison evaluated at validation time.
func today(name string, passes func(order int) bool) Check {
	return Check{
		name: name,
		passesCtx: func(ctx context.Context, f validation.Field) bool {
			value, ok := parseMoment(f.Value)
			if !ok {
				return false
			}
			day := time.Now().UTC().Format(time.DateOnly)
			return passes(strings.Compare(value.t.UTC().Format(time.DateOnly), day))
		},
	}
}

// calendar accepts a time.Time at 00:00:00 or a YYYY-MM-DD string.
func calendar(value any) (time.Time, bool) {
	if t, ok := value.(time.Time); ok {
		return t, t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0
	}
	text, ok := stringValue(value)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.DateOnly, text)
	return t, err == nil
}

// instant accepts any time.Time or an RFC 3339 string.
func instant(value any) (time.Time, bool) {
	if t, ok := value.(time.Time); ok {
		return t, true
	}
	text, ok := stringValue(value)
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, text)
	return t, err == nil
}

// stringValue accepts both string and defined string types.
func stringValue(value any) (string, bool) {
	if text, ok := value.(string); ok {
		return text, true
	}
	if value != nil {
		if rv := reflect.ValueOf(value); rv.Kind() == reflect.String {
			return rv.String(), true
		}
	}
	return "", false
}
