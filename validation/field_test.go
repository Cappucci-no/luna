package validation_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

// inspect is a rule written against the public Field surface, so it fails when
// accessors or label resolution change.
type inspect struct {
	seen   validation.Field
	reject bool
}

func (i *inspect) Validate(_ context.Context, field validation.Field) error {
	i.seen = field
	if i.reject {
		return field.Fail("inspect", "custom failure", map[string]string{"value": field.Path})
	}

	return nil
}

func TestFieldReportsValueKindAndLabel(t *testing.T) {
	type input struct {
		Age int `json:"age"`
	}

	in := input{Age: 42}
	check := &inspect{}
	errs, err := validation.Validate(context.Background(), &in, rule.Field(&in.Age, check))
	if err != nil {
		t.Fatalf("hard error: %v", err)
	}
	if errs.Any() {
		t.Fatalf("unexpected errors: %v", errs)
	}

	if check.seen.Path != "age" {
		t.Fatalf("Path = %q, want age", check.seen.Path)
	}
	// The JSON tag is the label, so messages read "age", not "Age".
	if check.seen.Label() != "age" {
		t.Fatalf("Label = %q, want age", check.seen.Label())
	}
	if check.seen.Kind() != validation.KindNumeric {
		t.Fatalf("Kind = %v, want %v", check.seen.Kind(), validation.KindNumeric)
	}
	if value, ok := check.seen.Int(); !ok || value != 42 {
		t.Fatalf("Int() = %d, %v", value, ok)
	}
	if _, ok := check.seen.String(); ok {
		t.Fatal("Int must not report a string")
	}
}

func TestFieldFailureCarriesRuleAndReplace(t *testing.T) {
	type input struct {
		Name string `json:"name"`
	}

	in := input{Name: "luna"}
	errs, err := validation.Validate(context.Background(), &in, rule.Field(&in.Name, &inspect{reject: true}))
	if err != nil {
		t.Fatalf("hard error: %v", err)
	}

	want := "custom failure"
	if got := errs.Messages("name"); len(got) != 1 || got[0] != want {
		t.Fatalf("messages = %v, want [%q]", got, want)
	}
}
