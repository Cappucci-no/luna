package validation_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type messages struct {
	Status string `json:"status"`
}

type messageValue[T any] struct {
	Value T `json:"value"`
}

func TestDefaultMessageNamesRuleAndLabel(t *testing.T) {
	errs := validateMessages(t, "luna", rule.Max(2))
	assert.Equal(t, []string{"The status field must not be greater than 2 characters."}, errs.Messages("status"))
}

func TestMessageOverridesDefault(t *testing.T) {
	errs := validateMessages(t, "luna", rule.Message(rule.Max(2), "invalid"))
	assert.Equal(t, []string{"invalid"}, errs.Messages("status"))
}

func TestMessageReplacesPlaceholders(t *testing.T) {
	tests := []struct {
		name  string
		value string
		rules []validation.Rule
		want  string
	}{
		{
			name:  "built-in bound",
			value: "luna",
			rules: []validation.Rule{rule.Message(rule.Max(2), "status must stay within :max")},
			want:  "status must stay within 2",
		},
		{
			name:  "attribute casing",
			value: "luna",
			rules: []validation.Rule{rule.Message(rule.Email, ":attribute|:Attribute|:ATTRIBUTE")},
			want:  "status|Status|STATUS",
		},
		{
			name:  "suffix after known placeholder",
			value: "luna",
			rules: []validation.Rule{rule.Message(rule.Email, ":attributeX|:attributes|:indexed")},
			want:  "statusX|statuss|:indexed",
		},
		{
			name:  "unindexed position placeholders stay literal",
			value: "luna",
			rules: []validation.Rule{rule.Message(rule.Email, ":index|:position|:positioned")},
			want:  ":index|:position|:positioned",
		},
		{
			name:  "non-placeholder colons preserved",
			value: "luna",
			rules: []validation.Rule{rule.Message(rule.Email, "at 10:30 :unknown :attribute:attribute")},
			want:  "at 10:30 :unknown statusstatus",
		},
		{
			name:  "custom replacements prefer longest prefix",
			value: "luna",
			rules: []validation.Rule{rule.Func(func(_ context.Context, field validation.Field) error {
				return field.Fail("custom", ":value|:attributeX|:attribute", map[string]string{
					"value":      "kept",
					"attributeX": "long",
					"attribute":  "override",
				})
			})},
			want: "kept|long|override",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			errs := validateMessages(t, test.value, test.rules...)
			assert.Equal(t, []string{test.want}, errs.Messages("status"))
		})
	}
}

func TestIndexedPlaceholders(t *testing.T) {
	type input struct {
		Tags []string `json:"tags"`
	}
	in := &input{Tags: []string{"not-an-email", "still-bad"}}
	const text = ":attribute|:Attribute|:ATTRIBUTE|:index|:position|:unknown"
	errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Tags,
		rule.Each(rule.Email.Message(text)).Label("headline"),
	))
	require.NoError(t, err)
	assert.Len(t, errs, 2)
	assert.Equal(t, []string{"headline|Headline|HEADLINE|0|1|:unknown"}, errs.Messages("tags.0"))
	assert.Equal(t, []string{"headline|Headline|HEADLINE|1|2|:unknown"}, errs.Messages("tags.1"))
}

func TestDefaultMessageVariesByKind(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		tests := []struct {
			name  string
			value string
			rules []validation.Rule
			want  string
		}{
			{name: "required", value: "", rules: []validation.Rule{rule.Required}, want: "The value field is required."},
			{name: "max", value: "luna", rules: []validation.Rule{rule.Max(2)}, want: "The value field must not be greater than 2 characters."},
			{name: "min", value: "luna", rules: []validation.Rule{rule.Min(5)}, want: "The value field must be at least 5 characters."},
			{name: "size", value: "luna", rules: []validation.Rule{rule.Size(5)}, want: "The value field must be 5 characters."},
			{name: "between", value: "luna", rules: []validation.Rule{rule.Between(5, 8)}, want: "The value field must be between 5 and 8 characters."},
			{name: "email", value: "luna", rules: []validation.Rule{rule.Email}, want: "The value field must be a valid email address."},
			{name: "unknown rule", value: "luna", rules: []validation.Rule{rule.Func(func(_ context.Context, field validation.Field) error {
				return field.Fail("custom", "", nil)
			})}, want: "The value field is invalid."},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				errs := validateMessageValue(t, test.value, test.rules...)
				assert.Equal(t, []string{test.want}, errs.Messages("value"))
			})
		}
	})

	t.Run("numeric", func(t *testing.T) {
		tests := []struct {
			name  string
			value int
			rules []validation.Rule
			want  string
		}{
			{name: "max", value: 5, rules: []validation.Rule{rule.Max(3)}, want: "The value field must not be greater than 3."},
			{name: "min", value: 5, rules: []validation.Rule{rule.Min(10)}, want: "The value field must be at least 10."},
			{name: "size", value: 5, rules: []validation.Rule{rule.Size(7)}, want: "The value field must be 7."},
			{name: "between", value: 5, rules: []validation.Rule{rule.Between(10, 20)}, want: "The value field must be between 10 and 20."},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				errs := validateMessageValue(t, test.value, test.rules...)
				assert.Equal(t, []string{test.want}, errs.Messages("value"))
			})
		}
	})

	t.Run("array", func(t *testing.T) {
		value := []string{"a", "b"}
		tests := []struct {
			name  string
			rules []validation.Rule
			want  string
		}{
			{name: "max", rules: []validation.Rule{rule.Max(1)}, want: "The value field must not have more than 1 items."},
			{name: "min", rules: []validation.Rule{rule.Min(3)}, want: "The value field must have at least 3 items."},
			{name: "size", rules: []validation.Rule{rule.Size(1)}, want: "The value field must contain 1 items."},
			{name: "between", rules: []validation.Rule{rule.Between(3, 5)}, want: "The value field must have between 3 and 5 items."},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				errs := validateMessageValue(t, value, test.rules...)
				assert.Equal(t, []string{test.want}, errs.Messages("value"))
			})
		}
	})
}

func TestMessageCapitalizesUnicodeLabel(t *testing.T) {
	in := &messages{}
	errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Status, rule.Required.Message(":Attribute requested.")).Label("élan"))
	require.NoError(t, err)
	assert.Equal(t, []string{"Élan requested."}, errs.Messages("status"))
}

func validateMessages(t *testing.T, value string, rules ...validation.Rule) validation.Errors {
	t.Helper()
	in := messages{Status: value}
	errs, err := validation.Validate(t.Context(), &in, rule.Field(&in.Status, rules...))
	require.NoError(t, err)

	return errs
}

func validateMessageValue[T any](t *testing.T, value T, rules ...validation.Rule) validation.Errors {
	t.Helper()
	in := &messageValue[T]{Value: value}
	errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Value, rules...))
	require.NoError(t, err)

	return errs
}
