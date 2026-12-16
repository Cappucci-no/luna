package rule_test

import (
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

func TestPasswordRules(t *testing.T) {
	for _, test := range []struct {
		name  string
		value string
		rules []validation.Rule
		fails bool
	}{
		{"default rejects short", "luna123", []validation.Rule{rule.Password}, true},
		{"default accepts eight", "luna1234", []validation.Rule{rule.Password}, false},
		{"min override", "luna1234", []validation.Rule{rule.Password.Min(12)}, true},
		{"numbers required", "lunapass!", []validation.Rule{rule.Password.Numbers()}, true},
		{"numbers accepted", "lunapass1", []validation.Rule{rule.Password.Numbers()}, false},
		{"mixed case required", "lunapass", []validation.Rule{rule.Password.MixedCase()}, true},
		{"symbols required", "lunapass", []validation.Rule{rule.Password.Symbols()}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := form{Code: test.value}
			errs := validate(t, &field, rule.Field(&field.Code, test.rules...))
			if errs.Any() != test.fails {
				t.Fatalf("errors = %v, want fails = %v", errs, test.fails)
			}
		})
	}
}
