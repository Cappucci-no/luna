package rule_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pair struct {
	Password string `json:"password"`
	Confirm  string `json:"password_confirmation"`
}

func TestInAndNotIn(t *testing.T) {
	tests := []struct {
		name  string
		value string
		rules []validation.Rule
		fails bool
		want  string
	}{
		{"in pass", "beta", []validation.Rule{rule.In("alpha", "beta")}, false, ""},
		{"in fail", "gamma", []validation.Rule{rule.In("alpha", "beta")}, true, "The selected code is invalid."},
		{"not in pass", "gamma", []validation.Rule{rule.NotIn("alpha", "beta")}, false, ""},
		{"not in fail", "beta", []validation.Rule{rule.NotIn("alpha", "beta")}, true, "The selected code is invalid."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			field := form{Code: test.value}
			errs := validate(t, &field, rule.Field(&field.Code, test.rules...))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("code"))
			}
		})
	}
}

func TestInAndNotInFormatValues(t *testing.T) {
	tests := []struct {
		name  string
		rule  validation.Rule
		field validation.Field
		fails bool
		want  map[string]string
	}{
		{"in compares numeric text", rule.In(1, 2), validation.Field{Value: 1}, false, nil},
		{"in formats non-string values", rule.In(1, 2), validation.Field{Value: 3}, true, map[string]string{"values": "1, 2"}},
		{"in rejects nil values not listed", rule.In("a"), validation.Field{Value: nil}, true, map[string]string{"values": "a"}},
		{"in with no values", rule.In(), validation.Field{Value: "a"}, true, map[string]string{"values": ""}},
		{"not in rejects matching numeric text", rule.NotIn(1, 2), validation.Field{Value: 2}, true, nil},
		{"not in accepts other numeric value", rule.NotIn(1, 2), validation.Field{Value: 3}, false, nil},
		{"not in with no values accepts anything", rule.NotIn(), validation.Field{Value: "a"}, false, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.rule.Validate(context.Background(), test.field)
			if !test.fails {
				assert.NoError(t, err)
				return
			}
			failure := requireFailure(t, test.rule, test.field)
			assert.Equal(t, test.want, failure.Replace)
		})
	}
}

func TestSameDifferentAndConfirmed(t *testing.T) {
	tests := []struct {
		name     string
		password string
		confirm  string
		field    func(*pair) *string
		rules    func(*pair) []validation.Rule
		fails    bool
		path     string
		want     string
	}{
		{"same pass", "secret", "secret", func(p *pair) *string { return &p.Confirm }, func(p *pair) []validation.Rule { return []validation.Rule{rule.Same(&p.Password)} }, false, "password_confirmation", ""},
		{"same fail", "secret", "other", func(p *pair) *string { return &p.Confirm }, func(p *pair) []validation.Rule { return []validation.Rule{rule.Same(&p.Password)} }, true, "password_confirmation", "The password confirmation field must match password."},
		{"different pass", "secret", "other", func(p *pair) *string { return &p.Confirm }, func(p *pair) []validation.Rule { return []validation.Rule{rule.Different(&p.Password)} }, false, "password_confirmation", ""},
		{"different fail", "secret", "secret", func(p *pair) *string { return &p.Confirm }, func(p *pair) []validation.Rule { return []validation.Rule{rule.Different(&p.Password)} }, true, "password_confirmation", "The password confirmation field and password must be different."},
		{"confirmed pass when blank", "", "", func(p *pair) *string { return &p.Password }, func(*pair) []validation.Rule { return []validation.Rule{rule.Confirmed()} }, false, "password", ""},
		{"confirmed matching values", "secret", "secret", func(p *pair) *string { return &p.Password }, func(*pair) []validation.Rule { return []validation.Rule{rule.Confirmed()} }, false, "password", ""},
		{"confirmed fail", "secret", "other", func(p *pair) *string { return &p.Password }, func(*pair) []validation.Rule { return []validation.Rule{rule.Confirmed()} }, true, "password", "The password field confirmation does not match."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p := pair{Password: test.password, Confirm: test.confirm}
			errs := validate(t, &p, rule.Field(test.field(&p), test.rules(&p)...))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages(test.path))
			}
		})
	}
}

func TestSameDifferentLabelsAndTextForms(t *testing.T) {
	p := pair{Password: "secret", Confirm: "other"}
	errs := validate(t, &p, rule.Field(&p.Confirm, rule.Same(&p.Password)).Label("confirmation"))
	assert.Equal(t, []string{"The confirmation field must match password."}, errs.Messages("password_confirmation"))

	p.Confirm = "secret"
	errs = validate(t, &p, rule.Field(&p.Confirm, rule.Different(&p.Password)).Label("confirmation"))
	assert.Equal(t, []string{"The confirmation field and password must be different."}, errs.Messages("password_confirmation"))

	nums := struct {
		Primary any `json:"primary"`
		Backup  any `json:"backup"`
	}{Primary: 1, Backup: "1"}
	errs = validate(t, &nums,
		rule.Field(&nums.Backup, rule.Same(&nums.Primary)),
		rule.Field(&nums.Backup, rule.Different(&nums.Primary)),
	)
	assert.Equal(t, []string{"The backup field and primary must be different."}, errs.Messages("backup"))

	nums.Backup = 2
	errs = validate(t, &nums,
		rule.Field(&nums.Backup, rule.Same(&nums.Primary)),
		rule.Field(&nums.Backup, rule.Different(&nums.Primary)),
	)
	assert.Equal(t, []string{"The backup field must match primary."}, errs.Messages("backup"))
}

func TestSameAndDifferentReferencePanics(t *testing.T) {
	var p pair
	tests := []struct {
		name    string
		rule    validation.Rule
		message string
	}{
		{"same outside validation.For", rule.Same(&p.Password), "validation: rule.same must be used inside validation.For"},
		{"different outside validation.For", rule.Different(&p.Password), "validation: rule.different must be used inside validation.For"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.PanicsWithValue(t, test.message, func() {
				_ = test.rule.Validate(context.Background(), validation.Field{Value: "secret"})
			})
		})
	}
}

func TestConfirmedFailurePreservesRule(t *testing.T) {
	failure := requireFailure(t, rule.Confirmed(), validation.Field{Value: "secret"})
	assert.Equal(t, "confirmed", failure.Rule)
	assert.Empty(t, failure.Message)
	assert.Nil(t, failure.Replace)
}

func TestDistinct(t *testing.T) {
	type items struct {
		Tags   []string       `json:"tags"`
		IDs    [2]int         `json:"ids"`
		Values []any          `json:"values"`
		Meta   map[string]int `json:"meta"`
		Code   string         `json:"code"`
	}
	tests := []struct {
		name  string
		fill  func(*items)
		key   string
		fails bool
	}{
		{"unique slice passes", func(f *items) { f.Tags = []string{"a", "b"} }, "tags", false},
		{"duplicate slice fails", func(f *items) { f.Tags = []string{"a", "a"} }, "tags", true},
		{"empty slice passes", func(f *items) { f.Tags = []string{} }, "tags", false},
		{"unique array passes", func(f *items) { f.IDs = [2]int{1, 2} }, "ids", false},
		{"duplicate array fails", func(f *items) { f.IDs = [2]int{2, 2} }, "ids", true},
		{"different types with same text fail", func(f *items) { f.Values = []any{1, "1"} }, "values", true},
		{"maps are not compared", func(f *items) { f.Meta = map[string]int{"a": 1} }, "meta", false},
		{"strings are ignored", func(f *items) { f.Code = "aa" }, "code", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var f items
			test.fill(&f)
			var binding validation.FieldRules
			switch test.key {
			case "tags":
				binding = rule.Field(&f.Tags, rule.Distinct)
			case "ids":
				binding = rule.Field(&f.IDs, rule.Distinct)
			case "values":
				binding = rule.Field(&f.Values, rule.Distinct)
			case "meta":
				binding = rule.Field(&f.Meta, rule.Distinct)
			default:
				binding = rule.Field(&f.Code, rule.Distinct)
			}
			errs := validate(t, &f, binding)
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{"The " + test.key + " field has a duplicate value."}, errs.Messages(test.key))
			}
		})
	}
}
