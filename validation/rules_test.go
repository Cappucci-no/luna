package validation_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type storeUser struct {
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	Age      int      `json:"age"`
	Tags     []string `json:"tags"`
	Password string   `json:"password"`
}

func (f *storeUser) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(20)),
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.Age, rule.Min(18)),
		rule.Field(&f.Tags, rule.Each(rule.Required, rule.Max(10))),
		rule.Field(&f.Password, rule.Required, rule.Confirmed()),
	)
}

func validate(t *testing.T, u *storeUser) validation.Errors {
	t.Helper()
	errs, err := validation.Validate(context.Background(), u)
	if err != nil {
		t.Fatalf("unexpected hard error: %v", err)
	}
	return errs
}

func TestPassesValid(t *testing.T) {
	type form struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	f := &form{Name: "Ada", Email: "ada@example.com"}
	errs, err := validation.Validate(context.Background(), f,
		rule.Field(&f.Name, rule.Required, rule.Max(20)),
		rule.Field(&f.Email, rule.Required, rule.Email),
	)
	if err != nil || errs.Any() {
		t.Fatalf("unexpected errors: %v %v", errs, err)
	}
}

func TestRequiredAndMax(t *testing.T) {
	u := &storeUser{Email: "ada@example.com"}
	errs := validate(t, u)
	if got := errs.Messages("name"); len(got) == 0 {
		t.Fatalf("expected name required, got %v", errs)
	}
}

func TestMaxMessageUsesAttributeAndBound(t *testing.T) {
	u := &storeUser{Name: "this-name-is-way-too-long", Email: "ada@example.com"}
	errs := validate(t, u)
	msgs := errs.Messages("name")
	if len(msgs) != 1 || msgs[0] != "The name field must not be greater than 20 characters." {
		t.Fatalf("message: %q", msgs)
	}
}

func TestEmailInvalid(t *testing.T) {
	u := &storeUser{Name: "Ada", Email: "not-an-email"}
	errs := validate(t, u)
	if len(errs.Messages("email")) == 0 {
		t.Fatalf("expected email error: %v", errs)
	}
}

func TestMinNumeric(t *testing.T) {
	u := &storeUser{Name: "Ada", Email: "ada@example.com", Age: 10}
	errs := validate(t, u)
	msgs := errs.Messages("age")
	want := "The age field must be at least 18."
	if len(msgs) != 1 || msgs[0] != want {
		t.Fatalf("age: %q", msgs)
	}
}

func TestEachExpandsList(t *testing.T) {
	u := &storeUser{Name: "Ada", Email: "ada@example.com", Age: 30, Tags: []string{"ok", ""}}
	errs := validate(t, u)
	msgs := errs.Messages("tags.1")
	if len(msgs) == 0 {
		t.Fatalf("expected tags.1 error, got %v", errs)
	}
}

func TestCustomMessageAndLabel(t *testing.T) {
	type form struct {
		Title string `json:"title"`
	}
	f := &form{}
	errs, err := validation.Validate(context.Background(), f,
		rule.Field(&f.Title, rule.Required.Message("Add a :attribute.")).Label("headline"),
	)
	if err != nil {
		t.Fatal(err)
	}
	msgs := errs.Messages("title")
	if len(msgs) != 1 || msgs[0] != "Add a headline." {
		t.Fatalf("message: %q", msgs)
	}
}

func TestCustomFuncRule(t *testing.T) {
	type form struct {
		Username string `json:"username"`
	}
	f := &form{Username: "admin"}
	_, err := validation.Validate(context.Background(), f,
		rule.Field(&f.Username, rule.Func(func(_ context.Context, field validation.Field) error {
			if s, _ := field.String(); s == "admin" {
				return field.Fail("reserved", "The :attribute is reserved.", nil)
			}
			return nil
		})),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func BenchmarkValidation(b *testing.B) {
	input := &storeUser{Name: "Ada", Email: "ada@example.com", Age: 28, Tags: []string{"one", "two"}, Password: "secret"}
	v := validation.Validator{Rules: validation.For(input,
		rule.Field(&input.Name, rule.Required, rule.Max(20)),
		rule.Field(&input.Tags, rule.Each(rule.Bail, rule.Required, rule.Max(10))),
	)}

	b.ReportAllocs()
	for b.Loop() {
		failed, err := v.Validate(b.Context(), validation.Input{Target: input})
		if err != nil || failed.Any() {
			b.Fatal(failed, err)
		}
	}
}

func TestBailAppliesToEachItemRegardlessOfRuleOrder(t *testing.T) {
	input := &storeUser{Tags: []string{"a", "b"}}
	v := validation.Validator{Rules: validation.For(input,
		rule.Field(&input.Tags, rule.Each(rule.Min(3), rule.Email, rule.Bail)),
	)}

	for range 2 {
		failed, err := v.Validate(t.Context(), validation.Input{Target: input})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"tags.0", "tags.1"} {
			if len(failed.Messages(path)) != 1 {
				t.Fatalf("%s: got %v, want one failure", path, failed.Messages(path))
			}
		}
	}
}

func TestPartialInputLeavesOmittedFieldsAlone(t *testing.T) {
	input := &storeUser{}
	failed, err := (validation.Validator{}).Validate(t.Context(), validation.Input{
		Target: input,
		Data:   map[string]any{"email": "invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 1 || len(failed.Messages("email")) != 1 {
		t.Fatalf("unexpected validation errors: %#v", failed)
	}
}

func TestExplicitEmptyRulesOverrideProvider(t *testing.T) {
	input := &storeUser{}
	v := validation.Validator{Rules: validation.For(input)}
	failed, err := v.Validate(t.Context(), validation.Input{Target: input})
	if err != nil || failed.Any() {
		t.Fatalf("empty rules returned %v, %v", failed, err)
	}
}
