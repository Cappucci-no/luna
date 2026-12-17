package rule

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/Cappucci-no/luna/validation"
)

var Date = Check{name: "date", passes: func(f validation.Field) bool {
	_, ok := calendar(f.Value)
	return ok
}}

var DateTime = Check{name: "date", passes: func(f validation.Field) bool {
	_, ok := instant(f.Value)
	return ok
}}

var Timezone = Check{name: "timezone", passes: func(f validation.Field) bool {
	name, ok := f.String()
	if !ok || name == "" || name == "Local" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}}

var AfterToday = today("after_today", func(order int) bool { return order > 0 })

var TodayOrAfter = today("today_or_after", func(order int) bool { return order >= 0 })

var BeforeToday = today("before_today", func(order int) bool { return order < 0 })

var TodayOrBefore = today("today_or_before", func(order int) bool { return order <= 0 })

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

func After(other any) Check { return dated("after", other, func(o int) bool { return o > 0 }) }

func AfterOrEqual(other any) Check {
	return dated("after_or_equal", other, func(o int) bool { return o >= 0 })
}

func Before(other any) Check { return dated("before", other, func(o int) bool { return o < 0 }) }

func BeforeOrEqual(other any) Check {
	return dated("before_or_equal", other, func(o int) bool { return o <= 0 })
}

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
