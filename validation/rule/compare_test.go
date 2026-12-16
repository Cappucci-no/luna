package rule_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

func TestInAndNotIn(t *testing.T) {
	for _, test := range []struct {
		name  string
		value string
		rules []validation.Rule
		fails bool
	}{
		{"in pass", "beta", []validation.Rule{rule.In("alpha", "beta")}, false},
		{"in fail", "gamma", []validation.Rule{rule.In("alpha", "beta")}, true},
		{"not in pass", "gamma", []validation.Rule{rule.NotIn("alpha", "beta")}, false},
		{"not in fail", "beta", []validation.Rule{rule.NotIn("alpha", "beta")}, true},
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

// pair models a password and its confirmation, the shape Same and Confirmed
// serve.
type pair struct {
	Password string `json:"password"`
	Confirm  string `json:"password_confirmation"`
}

func TestSameDifferentAndConfirmed(t *testing.T) {
	for _, test := range []struct {
		name     string
		password string
		confirm  string
		rules    func(*pair) []validation.Rule
		fails    bool
	}{
		{"same pass", "secret", "secret", func(p *pair) []validation.Rule { return []validation.Rule{rule.Same(&p.Password)} }, false},
		{"same fail", "secret", "other", func(p *pair) []validation.Rule { return []validation.Rule{rule.Same(&p.Password)} }, true},
		{"different pass", "secret", "other", func(p *pair) []validation.Rule { return []validation.Rule{rule.Different(&p.Password)} }, false},
		{"different fail", "secret", "secret", func(p *pair) []validation.Rule { return []validation.Rule{rule.Different(&p.Password)} }, true},
		{"confirmed pass", "", "", func(*pair) []validation.Rule { return []validation.Rule{rule.Confirmed()} }, false},
		{"confirmed fail", "secret", "other", func(*pair) []validation.Rule { return []validation.Rule{rule.Confirmed()} }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := pair{Password: test.password, Confirm: test.confirm}
			errs, err := validation.Validate(context.Background(), &p, rule.Field(&p.Confirm, test.rules(&p)...))
			if err != nil {
				t.Fatalf("hard error: %v", err)
			}
			if errs.Any() != test.fails {
				t.Fatalf("errors = %v, want fails = %v", errs, test.fails)
			}
		})
	}
}

func TestDistinct(t *testing.T) {
	field := form{Tags: []string{"a", "b"}}
	if errs := validate(t, &field, rule.Field(&field.Tags, rule.Distinct)); errs.Any() {
		t.Fatalf("unique tags must pass: %v", errs)
	}

	field = form{Tags: []string{"a", "a"}}
	errs := validate(t, &field, rule.Field(&field.Tags, rule.Distinct))
	if !errs.Any() {
		t.Fatal("duplicate tags must fail Distinct")
	}
}
