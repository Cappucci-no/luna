package rule_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type form struct {
	Name  string   `json:"name"`
	Email string   `json:"email"`
	Age   int      `json:"age"`
	Tags  []string `json:"tags"`
	Code  string   `json:"code"`
}

// validate runs full validation and requires that no hard error occurs.
func validate[T any](t *testing.T, target *T, fields ...validation.FieldRules) validation.Errors {
	t.Helper()
	errs, err := validation.Validate(context.Background(), target, fields...)
	require.NoError(t, err)
	return errs
}

// requireFailure runs a rule directly and extracts its failure.
func requireFailure(t *testing.T, r validation.Rule, field validation.Field) *validation.Failure {
	t.Helper()
	err := r.Validate(context.Background(), field)
	require.Error(t, err)
	var failure *validation.Failure
	require.ErrorAs(t, err, &failure)
	return failure
}

// TestCoreRules keeps the original required/max coverage and checks message routing.
func TestCoreRules(t *testing.T) {
	tests := []struct {
		name  string
		value func(*form)
		fails bool
		key   string
	}{
		{"required pass", func(f *form) { f.Name = "x" }, false, ""},
		{"required fail", func(f *form) { f.Name = "" }, true, "name"},
		{"max fail", func(f *form) { f.Name = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxx" }, true, "name"},
		{"max pass", func(f *form) { f.Name = "xxxxxxxxxxxxxxxxxxxx" }, false, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var f form
			test.value(&f)
			errs := validate(t, &f, rule.Field(&f.Name, rule.Required, rule.Max(20)))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.key != "" {
				assert.NotEmpty(t, errs.Messages(test.key))
			}
		})
	}
}

func TestCheckMessageAndImplicit(t *testing.T) {
	check, ok := rule.Min(3).(rule.Check)
	require.True(t, ok)

	custom := check.Message("too short :min")
	assert.False(t, check.Implicit())
	assert.False(t, custom.Implicit())

	base := requireFailure(t, check, validation.Field{Value: 2})
	assert.Equal(t, "min", base.Rule)
	assert.Empty(t, base.Message)
	assert.Equal(t, map[string]string{"min": "3"}, base.Replace)

	failed := requireFailure(t, custom, validation.Field{Value: 2})
	assert.Equal(t, "min", failed.Rule)
	assert.Equal(t, "too short :min", failed.Message)
	assert.Equal(t, map[string]string{"min": "3"}, failed.Replace)

	f := form{Name: "lu"}
	errs := validate(t, &f, rule.Field(&f.Name, custom))
	assert.Equal(t, []string{"too short 3"}, errs.Messages("name"))

	assert.True(t, rule.Required.Implicit())
	assert.True(t, rule.Required.Message("custom").Implicit())
}

func TestFieldSpecAndLabel(t *testing.T) {
	var f form
	list := []validation.Rule{rule.Required, rule.Max(3)}
	spec := rule.Field(&f.Name, list...).Label("headline")
	ptr, got, label, invalid := spec.FieldSpec()

	assert.Equal(t, &f.Name, ptr)
	require.Len(t, got, 2)
	assert.Equal(t, "headline", label)
	assert.Empty(t, invalid)

	errs := validate(t, &f, spec)
	assert.Equal(t, []string{"The headline field is required."}, errs.Messages("name"))
}

func TestEachSpecAndValidation(t *testing.T) {
	each := rule.Each(rule.Required, rule.Max(3)).Label("tag")
	items, label := each.EachSpec()
	require.Len(t, items, 2)
	assert.Equal(t, "tag", label)

	f := form{Tags: []string{"ok", ""}}
	errs := validate(t, &f, rule.Field(&f.Tags, each))
	assert.Empty(t, errs.Messages("tags.0"))
	assert.Equal(t, []string{"The tag field is required."}, errs.Messages("tags.1"))

	f.Tags = []string{"ok", "toolong"}
	errs = validate(t, &f, rule.Field(&f.Tags, each))
	assert.Empty(t, errs.Messages("tags.0"))
	assert.Equal(t, []string{"The tag field must not be greater than 3 characters."}, errs.Messages("tags.1"))

	assert.PanicsWithValue(t, "validation: rule.Each must be used inside validation.For", func() {
		_ = each.Validate(context.Background(), validation.Field{})
	})
}

func TestWhenConditional(t *testing.T) {
	f := form{}

	assert.False(t, validate(t, &f, rule.Field(&f.Name, rule.When(false, rule.Required))).Any())
	assert.Equal(t, []string{"The name field is required."},
		validate(t, &f, rule.Field(&f.Name, rule.When(true, rule.Required))).Messages("name"))

	group, ok := rule.When(false, rule.Required).(interface {
		UnwrapRules() []validation.Rule
	})
	require.True(t, ok)
	assert.Empty(t, group.UnwrapRules())

	list := []validation.Rule{rule.Required}
	when := rule.When(true, list...)
	list[0] = rule.Email
	f.Name = "not-an-email"
	assert.False(t, validate(t, &f, rule.Field(&f.Name, when)).Any(), "When must clone its rule slice")

	assert.PanicsWithValue(t, "validation: rule.When must be used directly inside validation.For", func() {
		_ = when.Validate(context.Background(), validation.Field{})
	})
}

func TestMessageWrapping(t *testing.T) {
	assert.Nil(t, rule.Message(nil, "ignored"))

	wrapped := rule.Message(rule.Email, "bad email")
	base := requireFailure(t, rule.Email, validation.Field{Value: "nope"})
	assert.Equal(t, "email", base.Rule)
	assert.Empty(t, base.Message)

	failed := requireFailure(t, wrapped, validation.Field{Value: "nope"})
	assert.Equal(t, "email", failed.Rule)
	assert.Equal(t, "bad email", failed.Message)
	assert.Equal(t, base.Replace, failed.Replace)

	f := form{Email: "nope"}
	assert.Equal(t, []string{"bad email"}, validate(t, &f, rule.Field(&f.Email, wrapped)).Messages("email"))
	assert.Equal(t, []string{"The email field must be a valid email address."},
		validate(t, &f, rule.Field(&f.Email, rule.Email)).Messages("email"), "wrapping must not mutate the original rule")

	withReplace := rule.Message(rule.Min(3), "too short :min")
	failure := requireFailure(t, withReplace, validation.Field{Value: 2})
	assert.Equal(t, "min", failure.Rule)
	assert.Equal(t, "too short :min", failure.Message)
	assert.Equal(t, map[string]string{"min": "3"}, failure.Replace)

	sentinel := errors.New("boom")
	plain := rule.Message(rule.Func(func(context.Context, validation.Field) error {
		return sentinel
	}), "custom")
	err := plain.Validate(context.Background(), validation.Field{})
	require.ErrorIs(t, err, sentinel)

	implicit, ok := rule.Message(rule.Required, "custom").(interface{ Implicit() bool })
	require.True(t, ok)
	assert.True(t, implicit.Implicit())

	implicit, ok = plain.(interface{ Implicit() bool })
	require.True(t, ok)
	assert.False(t, implicit.Implicit())

	marker, ok := rule.Message(rule.Bail, "custom").(interface{ Bail() bool })
	require.True(t, ok)
	assert.True(t, marker.Bail())

	marker, ok = wrapped.(interface{ Bail() bool })
	require.True(t, ok)
	assert.False(t, marker.Bail())
}

func TestMessageResolvesWrappedReferences(t *testing.T) {
	p := struct {
		Password string `json:"password"`
		Confirm  string `json:"password_confirmation"`
	}{Password: "secret", Confirm: "other"}
	errs := validate(t, &p, rule.Field(&p.Confirm, rule.Message(rule.Same(&p.Password), "must match")))
	assert.Equal(t, []string{"must match"}, errs.Messages("password_confirmation"))

	f := form{Name: "lu"}
	errs = validate(t, &f, rule.Field(&f.Name, rule.Message(rule.Min(3), "short :attribute")))
	assert.Equal(t, []string{"short name"}, errs.Messages("name"))

	resolver := func(any) string {
		assert.Fail(t, "ResolveField called for a rule without a field reference")
		return ""
	}
	check := rule.Email
	assert.Error(t, check.ResolveField(resolver).Validate(context.Background(), validation.Field{Value: "nope"}))
}

func TestMessageWrapsEachAndWhenGroups(t *testing.T) {
	eachRule := rule.Message(rule.Each(rule.Required, nil, rule.Max(3)).Label("tag"), "bad tag")
	each, ok := eachRule.(rule.EachRule)
	require.True(t, ok)
	items, label := each.EachSpec()
	require.Len(t, items, 2)
	assert.Equal(t, "tag", label)

	f := form{Tags: []string{"", "toolong"}}
	errs := validate(t, &f, rule.Field(&f.Tags, eachRule))
	assert.Equal(t, []string{"bad tag"}, errs.Messages("tags.0"))
	assert.Equal(t, []string{"bad tag"}, errs.Messages("tags.1"))

	wrapped := rule.Message(rule.When(true, rule.Required, nil), "custom :attribute")
	f = form{}
	errs = validate(t, &f, rule.Field(&f.Name, wrapped))
	assert.Equal(t, []string{"custom name"}, errs.Messages("name"))

	group, ok := wrapped.(interface {
		UnwrapRules() []validation.Rule
	})
	require.True(t, ok)
	require.Len(t, group.UnwrapRules(), 1)
}

func TestBail(t *testing.T) {
	assert.NoError(t, rule.Bail.Validate(context.Background(), validation.Field{}))

	marker, ok := rule.Bail.(interface{ Bail() bool })
	require.True(t, ok)
	assert.True(t, marker.Bail())

	f := form{Code: "abc"}
	errs := validate(t, &f, rule.Field(&f.Code, rule.Min(5), rule.Max(1)))
	assert.Len(t, errs.Messages("code"), 2)

	errs = validate(t, &f, rule.Field(&f.Code, rule.Min(5), rule.Bail, rule.Max(1)))
	assert.Equal(t, []string{"The code field must be at least 5 characters."}, errs.Messages("code"))

	errs = validate(t, &f, rule.Field(&f.Code, rule.Min(1), rule.Bail, rule.Max(5)))
	assert.False(t, errs.Any())

	f.Tags = []string{"ok", "toolong"}
	errs = validate(t, &f, rule.Field(&f.Tags, rule.Each(rule.Bail, rule.Min(2), rule.Max(5)).Label("tag")))
	assert.Empty(t, errs.Messages("tags.0"))
	assert.Equal(t, []string{"The tag field must not be greater than 5 characters."}, errs.Messages("tags.1"))
}

func TestFuncReceivesContextAndField(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(context.Background(), key{}, "marker")
	var gotCtx context.Context
	var gotField validation.Field
	f := form{Name: "luna"}
	called := rule.Func(func(ctx context.Context, field validation.Field) error {
		gotCtx = ctx
		gotField = field
		return nil
	})

	errs, err := validation.Validate(ctx, &f, rule.Field(&f.Name, called))
	require.NoError(t, err)
	assert.False(t, errs.Any())
	assert.Equal(t, "marker", gotCtx.Value(key{}))
	assert.Equal(t, "name", gotField.Path)
	assert.Equal(t, "luna", gotField.Value)

	sentinel := errors.New("custom failure")
	err = rule.Func(func(context.Context, validation.Field) error {
		return sentinel
	}).Validate(ctx, validation.Field{})
	assert.ErrorIs(t, err, sentinel)
}
