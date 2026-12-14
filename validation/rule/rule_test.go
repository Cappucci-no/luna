package rule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type form struct {
	Name  string   `json:"name"`
	Email string   `json:"email"`
	Age   int      `json:"age"`
	Tags  []string `json:"tags"`
	Code  string   `json:"code"`
}

func validate(t *testing.T, f *form, fields ...validation.FieldRules) validation.Errors {
	t.Helper()
	errs, err := validation.Validate(context.Background(), f, fields...)
	if err != nil {
		t.Fatalf("hard error: %v", err)
	}
	return errs
}

func TestCoreRules(t *testing.T) {
	for _, test := range []struct {
		name  string
		value func(*form)
		field validation.FieldRules
		fails bool
		key   string
	}{
		{"required pass", func(f *form) { f.Name = "x" }, nil, false, ""},
		{"max fail", func(f *form) { f.Name = strings.Repeat("x", 30) }, nil, true, "name"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var f form
			test.value(&f)
			errs := validate(t, &f, rule.Field(&f.Name, rule.Required, rule.Max(20)))
			if test.fails != errs.Any() {
				t.Fatalf("fields: %v errs: %v", f, errs)
			}
			if test.key != "" && len(errs.Messages(test.key)) == 0 {
				t.Fatalf("missing %q in %v", test.key, errs)
			}
		})
	}
}

func TestInNotIn(t *testing.T) {
	f := form{Code: "beta"}
	errs := validate(t, &f, rule.Field(&f.Code, rule.In("alpha", "beta")))
	if errs.Any() {
		t.Fatalf("unexpected: %v", errs)
	}
	errs = validate(t, &f, rule.Field(&f.Code, rule.NotIn("alpha", "beta")))
	if !errs.Any() {
		t.Fatal("expected not_in failure")
	}
}

func TestEachDistinct(t *testing.T) {
	f := form{Tags: []string{"a", "a"}}
	errs := validate(t, &f, rule.Field(&f.Tags, rule.Each(rule.Distinct)))
	_ = errs
	// Distinct on the collection itself.
	errs = validate(t, &f, rule.Field(&f.Tags, rule.Distinct))
	if !errs.Any() {
		t.Fatalf("expected distinct failure: %v", errs)
	}
}

func TestWhenConditional(t *testing.T) {
	f := form{}
	// When(false) registers nothing.
	errs := validate(t, &f, rule.Field(&f.Name, rule.When(false, rule.Required)))
	if errs.Any() {
		t.Fatalf("unexpected: %v", errs)
	}
	errs = validate(t, &f, rule.Field(&f.Name, rule.When(true, rule.Required)))
	if !errs.Any() {
		t.Fatalf("expected required: %v", errs)
	}
}

func TestAcceptedDeclined(t *testing.T) {
	type terms struct {
		Agree    bool   `json:"agree"`
		Sure     string `json:"sure"`
		Declined bool   `json:"declined"`
	}
	f := &terms{Agree: true, Sure: "yes", Declined: false}
	if errs, _ := validation.Validate(context.Background(), f,
		rule.Field(&f.Agree, rule.Accepted),
		rule.Field(&f.Sure, rule.Accepted),
		rule.Field(&f.Declined, rule.Declined),
	); errs.Any() {
		t.Fatalf("accepted/declined rejected valid values: %v", errs)
	}
	f.Agree = false
	if errs, _ := validation.Validate(context.Background(), f, rule.Field(&f.Agree, rule.Accepted)); !errs.Any() {
		t.Fatal("false accepted")
	}
}

func TestEachExpandsItems(t *testing.T) {
	f := form{Tags: []string{"ok", ""}}
	errs := validate(t, &f, rule.Field(&f.Tags, rule.Each(rule.Required)))
	if len(errs.Messages("tags.1")) == 0 {
		t.Fatalf("expected tags.1: %v", errs)
	}
	if len(errs.Messages("tags.0")) != 0 {
		t.Fatalf("tags.0 should pass: %v", errs)
	}
}
