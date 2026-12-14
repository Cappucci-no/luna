package rule

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Cappucci-no/luna/validation"
)

// Date requires a valid calendar date in "2006-01-02" form, such as
// "2026-02-28".
var Date = Check{name: "date", passes: func(f validation.Field) bool {
	_, ok := calendar(f.Value)
	return ok
}}

// DateTime requires an RFC 3339 timestamp with a UTC offset, such as
// "2026-02-28T09:30:00Z".
var DateTime = Check{name: "date", passes: func(f validation.Field) bool {
	_, ok := instant(f.Value)
	return ok
}}

// Timezone requires a valid IANA time zone name such as "America/Chicago".
// Empty strings and "Local" fail.
var Timezone = Check{name: "timezone", passes: func(f validation.Field) bool {
	name, ok := f.String()
	if !ok || name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}}

// AfterToday requires a date or timestamp strictly after today in UTC.
var AfterToday = today("after_today", func(order int) bool { return order > 0 })

// TodayOrAfter requires today or a later date.
var TodayOrAfter = today("today_or_after", func(order int) bool { return order >= 0 })

// BeforeToday requires a date strictly before today.
var BeforeToday = today("before_today", func(order int) bool { return order < 0 })

// TodayOrBefore requires today or an earlier date.
var TodayOrBefore = today("today_or_before", func(order int) bool { return order <= 0 })

// DateFormat requires text matching one of the Go time layouts exactly.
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

// After requires a date or timestamp strictly after other, which may be a
// pointer to another field or a time.Time.
func After(other any) Check { return dated("after", other, func(o int) bool { return o > 0 }) }

// AfterOrEqual requires a date or timestamp on or after other.
func AfterOrEqual(other any) Check {
	return dated("after_or_equal", other, func(o int) bool { return o >= 0 })
}

// Before requires a date or timestamp strictly before other.
func Before(other any) Check { return dated("before", other, func(o int) bool { return o < 0 }) }

// BeforeOrEqual requires a date or timestamp on or before other.
func BeforeOrEqual(other any) Check {
	return dated("before_or_equal", other, func(o int) bool { return o <= 0 })
}

// DateEquals requires the same date or timestamp as other.
func DateEquals(other any) Check {
	return dated("date_equals", other, func(o int) bool { return o == 0 })
}

type moment struct {
	t       time.Time
	instant bool
}

func parseMoment(value any) (moment, bool) {
	if t, ok := calendar(value); ok {
		return moment{t: t}, true
	}
	t, ok := instant(value)
	return moment{t: t, instant: true}, ok
}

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

func today(name string, passes func(order int) bool) Check {
	return Check{
		name: name,
		passesCtx: func(ctx context.Context, f validation.Field) bool {
			value, ok := parseMoment(f.Value)
			if !ok {
				return false
			}
			today := time.Now().UTC().Format(time.DateOnly)
			return passes(strings.Compare(value.t.UTC().Format(time.DateOnly), today))
		},
	}
}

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
