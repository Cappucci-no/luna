package validation_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type messages struct {
	Status string `json:"status"`
}

func validateMessages(t *testing.T, value string, rules ...validation.Rule) validation.Errors {
	t.Helper()
	in := messages{Status: value}
	errs, err := validation.Validate(context.Background(), &in, rule.Field(&in.Status, rules...))
	if err != nil {
		t.Fatalf("hard error: %v", err)
	}

	return errs
}

func TestDefaultMessageNamesRuleAndLabel(t *testing.T) {
	errs := validateMessages(t, "luna", rule.Max(2))
	got := errs.Messages("status")
	if len(got) != 1 {
		t.Fatalf("messages = %v, want one", got)
	}

	// The default message renders the label and the rule bound, which is what
	// makes unbranded failures readable.
	for _, want := range []string{"status", "2"} {
		if !contains(got[0], want) {
			t.Fatalf("message %q lacks %q", got[0], want)
		}
	}
}

func TestMessageOverridesDefault(t *testing.T) {
	errs := validateMessages(t, "luna", rule.Message(rule.Max(2), "invalid"))
	got := errs.Messages("status")
	if len(got) != 1 || got[0] != "invalid" {
		t.Fatalf("messages = %v, want [invalid]", got)
	}
}

func TestMessageReplacesPlaceholders(t *testing.T) {
	errs := validateMessages(t, "luna", rule.Message(rule.Max(2), "status must stay within :max"))
	got := errs.Messages("status")
	if len(got) != 1 || got[0] != "status must stay within 2" {
		t.Fatalf("messages = %v", got)
	}
}

func contains(text, part string) bool {
	for i := 0; i+len(part) <= len(text); i++ {
		if text[i:i+len(part)] == part {
			return true
		}
	}

	return false
}
