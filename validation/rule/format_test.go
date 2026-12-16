package rule_test

import (
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

func TestFormatRules(t *testing.T) {
	for _, test := range []struct {
		name  string
		rule  validation.Rule
		value string
		fails bool
	}{
		{"email pass", rule.Email, "dev@luna.test", false},
		{"email fail", rule.Email, "dev@", true},
		{"url pass", rule.URL, "https://luna.test/docs", false},
		{"url fail", rule.URL, "/docs", true},
		{"alpha num pass", rule.AlphaNum, "luna2", false},
		{"alpha num fail", rule.AlphaNum, "luna-2", true},
		{"starts with pass", rule.StartsWith("v"), "v1", false},
		{"starts with fail", rule.StartsWith("v"), "1v", true},
		{"regex pass", rule.Regex(`^[a-z]{4}$`), "luna", false},
		{"regex fail", rule.Regex(`^[a-z]{4}$`), "Luna", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := form{Name: test.value}
			errs := validate(t, &field, rule.Field(&field.Name, test.rule))
			if errs.Any() != test.fails {
				t.Fatalf("errors = %v, want fails = %v", errs, test.fails)
			}
		})
	}
}
