package rule_test

import (
	"context"
	"testing"
	"time"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type datedForm struct {
	Start string `json:"start"`
	End   string `json:"end"`
	TZ    string `json:"tz"`
}

type timeForm struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type definedDate string

func TestDateValidation(t *testing.T) {
	tests := []struct {
		name  string
		rule  validation.Rule
		value string
		fails bool
		want  string
	}{
		{"valid date", rule.Date, "2026-02-28", false, ""},
		{"invalid calendar date", rule.Date, "2026-13-01", true, "The start field must be a valid date."},
		{"valid timestamp", rule.DateTime, "2026-02-28T09:30:00Z", false, ""},
		{"date is not a timestamp", rule.DateTime, "2026-02-28", true, "The start field must be a valid date."},
		{"valid timezone", rule.Timezone, "America/Chicago", false, ""},
		{"invalid timezone", rule.Timezone, "Not/AZone", true, "The start field must be a valid timezone."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := datedForm{Start: test.value}
			errs := validate(t, &f, rule.Field(&f.Start, test.rule))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("start"))
			}
		})
	}
}

func TestDateKindsAndCalendarBoundaries(t *testing.T) {
	at := time.Date(2026, 2, 28, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		rule  validation.Rule
		value any
		ok    bool
	}{
		{"date accepts calendar text", rule.Date, "2026-02-28", true},
		{"date accepts leap day", rule.Date, "2024-02-29", true},
		{"date rejects non-leap day", rule.Date, "2025-02-29", false},
		{"date rejects invalid month", rule.Date, "2026-13-01", false},
		{"date rejects timestamp", rule.Date, "2026-02-28T00:00:00Z", false},
		{"date accepts midnight time", rule.Date, at, true},
		{"date rejects time with clock", rule.Date, at.Add(time.Hour), false},
		{"date rejects nonzero minute or second", rule.Date, at.Add(time.Second), false},
		{"date accepts defined string", rule.Date, definedDate("2026-02-28"), true},
		{"date rejects non-string", rule.Date, 20260228, false},
		{"date rejects nil", rule.Date, nil, false},

		{"datetime accepts UTC timestamp", rule.DateTime, "2026-02-28T09:30:00Z", true},
		{"datetime accepts offset timestamp", rule.DateTime, "2026-02-28T09:30:00+08:00", true},
		{"datetime accepts time value", rule.DateTime, at.Add(9*time.Hour + 30*time.Minute), true},
		{"datetime accepts defined string", rule.DateTime, definedDate("2026-02-28T09:30:00Z"), true},
		{"datetime rejects date text", rule.DateTime, "2026-02-28", false},
		{"datetime rejects invalid timestamp", rule.DateTime, "2026-02-28T25:00:00Z", false},
		{"datetime rejects non-string", rule.DateTime, 42, false},

		{"timezone accepts zone", rule.Timezone, "America/Chicago", true},
		{"timezone accepts UTC", rule.Timezone, "UTC", true},
		{"timezone accepts defined string", rule.Timezone, definedDate("Europe/Paris"), true},
		{"timezone rejects Local", rule.Timezone, "Local", false},
		{"timezone rejects empty", rule.Timezone, "", false},
		{"timezone rejects whitespace", rule.Timezone, " ", false},
		{"timezone rejects unknown zone", rule.Timezone, "Not/AZone", false},
		{"timezone rejects non-string", rule.Timezone, 7, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.rule.Validate(context.Background(), validation.Field{Value: test.value})
			if test.ok {
				assert.NoError(t, err)
				return
			}
			assert.Error(t, err)
		})
	}
}

func TestDateFormatLayouts(t *testing.T) {
	tests := []struct {
		name    string
		layouts []string
		value   any
		ok      bool
		format  string
	}{
		{"valid layout", []string{"02/01/2006"}, "29/02/2024", true, ""},
		{"non-exact layout rejected", []string{"02/01/2006"}, "1/02/2024", false, "02/01/2006"},
		{"accepts second layout", []string{"02/01/2006", "2006-01-02"}, "2026-01-02", true, ""},
		{"accepts first layout", []string{"02/01/2006", "2006-01-02"}, "29/02/2024", true, ""},
		{"rejects impossible day", []string{"2006-01-02"}, "2026-02-30", false, "2006-01-02"},
		{"rejects trailing text", []string{"2006-01-02"}, "2026-01-02extra", false, "2006-01-02"},
		{"accepts defined string", []string{"2006-01-02"}, definedDate("2026-01-02"), true, ""},
		{"rejects non-string", []string{"2006-01-02"}, 20260102, false, "2006-01-02"},
		{"no layouts rejects text", nil, "2026-01-02", false, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := rule.DateFormat(test.layouts...)
			err := r.Validate(context.Background(), validation.Field{Value: test.value})
			if test.ok {
				assert.NoError(t, err)
				return
			}
			failure := requireFailure(t, r, validation.Field{Value: test.value})
			assert.Equal(t, "date_format", failure.Rule)
			assert.Equal(t, map[string]string{"format": test.format}, failure.Replace)
		})
	}

	f := datedForm{Start: "1/02/2024"}
	errs := validate(t, &f, rule.Field(&f.Start, rule.DateFormat("02/01/2006")))
	assert.Equal(t, []string{"The start field must match the format 02/01/2006."}, errs.Messages("start"))
}

func TestDateFieldComparisons(t *testing.T) {
	ops := []struct {
		name    string
		message string
		passes  func(int) bool
		bind    func(*datedForm) validation.Rule
	}{
		{"after", "The end field must be a date after start.", func(o int) bool { return o > 0 }, func(f *datedForm) validation.Rule { return rule.After(&f.Start) }},
		{"after_or_equal", "The end field must be a date after or equal to start.", func(o int) bool { return o >= 0 }, func(f *datedForm) validation.Rule { return rule.AfterOrEqual(&f.Start) }},
		{"before", "The end field must be a date before start.", func(o int) bool { return o < 0 }, func(f *datedForm) validation.Rule { return rule.Before(&f.Start) }},
		{"before_or_equal", "The end field must be a date before or equal to start.", func(o int) bool { return o <= 0 }, func(f *datedForm) validation.Rule { return rule.BeforeOrEqual(&f.Start) }},
		{"date_equals", "The end field must be a date equal to start.", func(o int) bool { return o == 0 }, func(f *datedForm) validation.Rule { return rule.DateEquals(&f.Start) }},
	}
	cases := []struct {
		name  string
		start string
		end   string
		order int
		valid bool
	}{
		{"later end", "2026-01-10", "2026-01-11", 1, true},
		{"equal dates", "2026-01-10", "2026-01-10", 0, true},
		{"earlier end", "2026-01-10", "2026-01-09", -1, true},
		{"invalid reference", "bad-date", "2026-01-11", 1, false},
		{"invalid field", "2026-01-10", "bad-date", 1, false},
	}
	for _, op := range ops {
		for _, tc := range cases {
			t.Run(op.name+"/"+tc.name, func(t *testing.T) {
				f := datedForm{Start: tc.start, End: tc.end}
				errs := validate(t, &f, rule.Field(&f.End, op.bind(&f)))
				pass := tc.valid && op.passes(tc.order)
				assert.Equal(t, !pass, errs.Any(), "errors: %v", errs)
				if pass {
					assert.Empty(t, errs.Messages("end"))
				} else {
					assert.Equal(t, []string{op.message}, errs.Messages("end"))
				}
			})
		}
	}
}

func TestDateComparisonsRequireMatchingForms(t *testing.T) {
	tests := []struct {
		name  string
		start string
		end   string
		bind  func(*datedForm) validation.Rule
		pass  bool
	}{
		{"equal instants with different offsets", "2026-01-01T00:00:00Z", "2025-12-31T19:00:00-05:00", func(f *datedForm) validation.Rule { return rule.DateEquals(&f.Start) }, true},
		{"later instant", "2026-01-01T00:00:00Z", "2026-01-01T00:00:01Z", func(f *datedForm) validation.Rule { return rule.After(&f.Start) }, true},
		{"earlier instant is not after", "2026-01-01T00:00:00Z", "2025-12-31T23:59:59Z", func(f *datedForm) validation.Rule { return rule.After(&f.Start) }, false},
		{"calendar values compare", "2026-01-01", "2026-01-02", func(f *datedForm) validation.Rule { return rule.After(&f.Start) }, true},
		{"calendar cannot compare with instant", "2026-01-01", "2026-01-02T00:00:00Z", func(f *datedForm) validation.Rule { return rule.After(&f.Start) }, false},
		{"instant cannot compare with calendar", "2026-01-01T00:00:00Z", "2026-01-02", func(f *datedForm) validation.Rule { return rule.Before(&f.Start) }, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := datedForm{Start: test.start, End: test.end}
			errs := validate(t, &f, rule.Field(&f.End, test.bind(&f)))
			if test.pass {
				assert.False(t, errs.Any(), "errors: %v", errs)
			} else {
				assert.True(t, errs.Any())
			}
		})
	}
}

func TestDateTimeFieldComparisons(t *testing.T) {
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock := time.Date(2026, 1, 1, 9, 30, 0, 0, time.UTC)
	tests := []struct {
		name  string
		start time.Time
		end   time.Time
		bind  func(*timeForm) validation.Rule
		pass  bool
	}{
		{"calendar time values compare", day, day.AddDate(0, 0, 1), func(f *timeForm) validation.Rule { return rule.After(&f.Start) }, true},
		{"clock time values compare", clock, clock.Add(time.Minute), func(f *timeForm) validation.Rule { return rule.After(&f.Start) }, true},
		{"equal clock values match", clock, clock.In(time.FixedZone("UTC+8", 8*3600)), func(f *timeForm) validation.Rule { return rule.DateEquals(&f.Start) }, true},
		{"calendar and clock forms differ", day, day.Add(time.Hour), func(f *timeForm) validation.Rule { return rule.After(&f.Start) }, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := timeForm{Start: test.start, End: test.end}
			errs := validate(t, &f, rule.Field(&f.End, test.bind(&f)))
			if test.pass {
				assert.False(t, errs.Any(), "errors: %v", errs)
			} else {
				assert.True(t, errs.Any())
			}
		})
	}
}

func TestDateFixedTimeComparisons(t *testing.T) {
	limit := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		value string
		bind  func() validation.Rule
		pass  bool
		want  string
	}{
		{"after later timestamp", "2026-06-01T00:00:00Z", func() validation.Rule { return rule.After(limit) }, true, ""},
		{"after equal timestamp", "2026-01-01T00:00:00Z", func() validation.Rule { return rule.After(limit) }, false, "The end field must be a date after 2026-01-01T00:00:00Z."},
		{"after earlier timestamp", "2025-12-31T23:59:59Z", func() validation.Rule { return rule.After(limit) }, false, "The end field must be a date after 2026-01-01T00:00:00Z."},
		{"after equal instant with offset", "2026-01-01T08:00:00+08:00", func() validation.Rule { return rule.After(limit) }, false, "The end field must be a date after 2026-01-01T00:00:00Z."},
		{"after rejects calendar text", "2026-06-01", func() validation.Rule { return rule.After(limit) }, false, "The end field must be a date after 2026-01-01T00:00:00Z."},
		{"after rejects invalid text", "bad", func() validation.Rule { return rule.After(limit) }, false, "The end field must be a date after 2026-01-01T00:00:00Z."},
		{"after_or_equal accepts equal", "2026-01-01T00:00:00Z", func() validation.Rule { return rule.AfterOrEqual(limit) }, true, ""},
		{"after_or_equal rejects earlier", "2025-12-31T23:59:59Z", func() validation.Rule { return rule.AfterOrEqual(limit) }, false, "The end field must be a date after or equal to 2026-01-01T00:00:00Z."},
		{"before accepts earlier", "2025-12-31T23:59:59Z", func() validation.Rule { return rule.Before(limit) }, true, ""},
		{"before rejects equal", "2026-01-01T00:00:00Z", func() validation.Rule { return rule.Before(limit) }, false, "The end field must be a date before 2026-01-01T00:00:00Z."},
		{"before_or_equal accepts equal", "2026-01-01T00:00:00Z", func() validation.Rule { return rule.BeforeOrEqual(limit) }, true, ""},
		{"before_or_equal rejects later", "2026-01-01T00:00:01Z", func() validation.Rule { return rule.BeforeOrEqual(limit) }, false, "The end field must be a date before or equal to 2026-01-01T00:00:00Z."},
		{"date_equals accepts equal", "2026-01-01T00:00:00Z", func() validation.Rule { return rule.DateEquals(limit) }, true, ""},
		{"date_equals accepts equal offset", "2026-01-01T08:00:00+08:00", func() validation.Rule { return rule.DateEquals(limit) }, true, ""},
		{"date_equals rejects different", "2026-01-01T00:00:01Z", func() validation.Rule { return rule.DateEquals(limit) }, false, "The end field must be a date equal to 2026-01-01T00:00:00Z."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := datedForm{End: test.value}
			errs := validate(t, &f, rule.Field(&f.End, test.bind()))
			if test.pass {
				assert.False(t, errs.Any(), "errors: %v", errs)
				return
			}
			assert.Equal(t, []string{test.want}, errs.Messages("end"))
		})
	}

	failure := requireFailure(t, rule.After(limit), validation.Field{Value: "2025-12-31T23:59:59Z"})
	assert.Equal(t, "after", failure.Rule)
	assert.Equal(t, map[string]string{
		"date":  "2026-01-01T00:00:00Z",
		"other": "2026-01-01T00:00:00Z",
	}, failure.Replace)
}

func TestDateComparisonArguments(t *testing.T) {
	tests := []struct {
		name    string
		check   func()
		message string
	}{
		{"after zero time", func() { _ = rule.After(time.Time{}) }, "validation: rule.after requires a non-zero time.Time"},
		{"after nil", func() { _ = rule.After(nil) }, "validation: rule.after takes a field pointer or time.Time, not <nil>"},
		{"after int", func() { _ = rule.After(42) }, "validation: rule.after takes a field pointer or time.Time, not int"},
		{"after typed nil pointer", func() { _ = rule.After((*time.Time)(nil)) }, "validation: rule.after takes a field pointer or time.Time, not *time.Time"},
		{"before zero time", func() { _ = rule.Before(time.Time{}) }, "validation: rule.before requires a non-zero time.Time"},
		{"after_or_equal invalid", func() { _ = rule.AfterOrEqual("2026-01-01") }, "validation: rule.after_or_equal takes a field pointer or time.Time, not string"},
		{"before_or_equal invalid", func() { _ = rule.BeforeOrEqual(nil) }, "validation: rule.before_or_equal takes a field pointer or time.Time, not <nil>"},
		{"date_equals invalid", func() { _ = rule.DateEquals(1.5) }, "validation: rule.date_equals takes a field pointer or time.Time, not float64"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.PanicsWithValue(t, test.message, test.check)
		})
	}
}

func TestTodayRules(t *testing.T) {
	now := time.Now().UTC()
	day := func(offset int) string {
		return now.AddDate(0, 0, offset).Format(time.DateOnly)
	}
	tests := []struct {
		name     string
		rule     validation.Rule
		value    any
		ok       bool
		wantRule string
	}{
		{"after_today accepts tomorrow", rule.AfterToday, day(1), true, "after_today"},
		{"after_today rejects today", rule.AfterToday, day(0), false, "after_today"},
		{"after_today rejects yesterday", rule.AfterToday, day(-1), false, "after_today"},
		{"today_or_after accepts today", rule.TodayOrAfter, day(0), true, "today_or_after"},
		{"today_or_after accepts tomorrow", rule.TodayOrAfter, day(1), true, "today_or_after"},
		{"today_or_after rejects yesterday", rule.TodayOrAfter, day(-1), false, "today_or_after"},
		{"before_today accepts yesterday", rule.BeforeToday, day(-1), true, "before_today"},
		{"before_today rejects today", rule.BeforeToday, day(0), false, "before_today"},
		{"before_today rejects tomorrow", rule.BeforeToday, day(1), false, "before_today"},
		{"today_or_before accepts today", rule.TodayOrBefore, day(0), true, "today_or_before"},
		{"today_or_before accepts yesterday", rule.TodayOrBefore, day(-1), true, "today_or_before"},
		{"today_or_before rejects tomorrow", rule.TodayOrBefore, day(1), false, "today_or_before"},
		{"accepts today timestamp", rule.TodayOrAfter, now.Format(time.RFC3339), true, "today_or_after"},
		{"accepts time value", rule.BeforeToday, now.AddDate(0, 0, -1), true, "before_today"},
		{"rejects invalid text", rule.AfterToday, "not-a-date", false, "after_today"},
		{"rejects non-string", rule.AfterToday, 1, false, "after_today"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.rule.Validate(context.Background(), validation.Field{Value: test.value})
			if test.ok {
				assert.NoError(t, err)
				return
			}
			failure := requireFailure(t, test.rule, validation.Field{Value: test.value})
			assert.Equal(t, test.wantRule, failure.Rule)
		})
	}

	f := datedForm{Start: day(0)}
	errs := validate(t, &f, rule.Field(&f.Start, rule.AfterToday))
	assert.Equal(t, []string{"The start field must be a date after today."}, errs.Messages("start"))
}
