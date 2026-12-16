package rule_test

import (
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

func TestPresenceRules(t *testing.T) {
	for _, test := range []struct {
		name  string
		value string
		rules func(*form) []validation.Rule
		fails bool
	}{
		{"required blank", "", func(f *form) []validation.Rule { return []validation.Rule{rule.Required} }, true},
		{"required set", "luna", func(f *form) []validation.Rule { return []validation.Rule{rule.Required} }, false},
		// Filled is not implicit, so a blank value never reaches it; Required is
		// what rejects emptiness.
		{"filled blank skips", "", func(f *form) []validation.Rule { return []validation.Rule{rule.Filled} }, false},
		{"filled set", "luna", func(f *form) []validation.Rule { return []validation.Rule{rule.Filled} }, false},
		{"accepted on", "on", func(f *form) []validation.Rule { return []validation.Rule{rule.Accepted} }, false},
		{"accepted no", "no", func(f *form) []validation.Rule { return []validation.Rule{rule.Accepted} }, true},
		{"declined no", "no", func(f *form) []validation.Rule { return []validation.Rule{rule.Declined} }, false},
		{"declined yes", "yes", func(f *form) []validation.Rule { return []validation.Rule{rule.Declined} }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := form{Name: test.value, Code: test.value}
			errs := validate(t, &field, rule.Field(&field.Name, test.rules(&field)...))
			if errs.Any() != test.fails {
				t.Fatalf("errors = %v, want fails = %v", errs, test.fails)
			}
		})
	}
}
