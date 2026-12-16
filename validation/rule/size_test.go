package rule_test

import (
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

func TestSizeRules(t *testing.T) {
	for _, test := range []struct {
		name  string
		rules []validation.Rule
		value string
		fails bool
	}{
		{"min pass", []validation.Rule{rule.Min(3)}, "luna", false},
		{"min fail", []validation.Rule{rule.Min(3)}, "lu", true},
		{"max pass", []validation.Rule{rule.Max(4)}, "luna", false},
		{"max fail", []validation.Rule{rule.Max(4)}, "lunar", true},
		{"size exact", []validation.Rule{rule.Size(4)}, "luna", false},
		{"size wrong", []validation.Rule{rule.Size(4)}, strings.Repeat("x", 5), true},
		{"between pass", []validation.Rule{rule.Between(2, 4)}, "luna", false},
		{"between fail", []validation.Rule{rule.Between(2, 4)}, "lunar", true},
		{"digits pass", []validation.Rule{rule.Digits(4)}, "1234", false},
		{"digits wrong length", []validation.Rule{rule.Digits(4)}, "123", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := form{Name: test.value}
			errs := validate(t, &field, rule.Field(&field.Name, test.rules...))
			if errs.Any() != test.fails {
				t.Fatalf("errors = %v, want fails = %v", errs, test.fails)
			}
		})
	}
}
