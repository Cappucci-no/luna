package rule_test

import (
	"context"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type definedString string

func TestFormatRules(t *testing.T) {
	tests := []struct {
		name  string
		rule  validation.Rule
		value string
		fails bool
		want  string
	}{
		{"email pass", rule.Email, "dev@luna.test", false, ""},
		{"email rejects display name", rule.Email, "Luna <dev@luna.test>", true, "The name field must be a valid email address."},
		{"email fail", rule.Email, "dev@", true, "The name field must be a valid email address."},
		{"url pass", rule.URL, "https://luna.test/docs", false, ""},
		{"url accepts http", rule.URL, "http://luna.test", false, ""},
		{"url fail", rule.URL, "/docs", true, "The name field must be a valid URL."},
		{"url rejects missing host", rule.URL, "mailto:dev@luna.test", true, "The name field must be a valid URL."},
		{"alpha pass", rule.Alpha, "Luna汉字", false, ""},
		{"alpha rejects digits", rule.Alpha, "luna2", true, "The name field must only contain letters."},
		{"alpha num pass", rule.AlphaNum, "luna2", false, ""},
		{"alpha num accepts unicode", rule.AlphaNum, "Luna2汉字", false, ""},
		{"alpha num fail", rule.AlphaNum, "luna-2", true, "The name field must only contain letters and numbers."},
		{"alpha dash pass", rule.AlphaDash, "luna-2_test", false, ""},
		{"alpha dash rejects space", rule.AlphaDash, "luna 2", true, "The name field must only contain letters, numbers, dashes, and underscores."},
		{"alpha dash rejects punctuation", rule.AlphaDash, "luna.test", true, "The name field must only contain letters, numbers, dashes, and underscores."},
		{"lowercase pass", rule.Lowercase, "luna2", false, ""},
		{"lowercase fail", rule.Lowercase, "Luna", true, "The name field must be lowercase."},
		{"uppercase pass", rule.Uppercase, "LUNA2", false, ""},
		{"uppercase fail", rule.Uppercase, "Luna", true, "The name field must be uppercase."},
		{"starts with pass", rule.StartsWith("v"), "v1", false, ""},
		{"starts with accepts later prefix", rule.StartsWith("LUNA-", "TEST-"), "TEST-1", false, ""},
		{"starts with fail", rule.StartsWith("v"), "1v", true, "The name field must start with one of the following: v."},
		{"starts with lists prefixes", rule.StartsWith("LUNA-", "TEST-"), "other", true, "The name field must start with one of the following: LUNA-, TEST-."},
		{"ends with pass", rule.EndsWith(".test"), "luna.test", false, ""},
		{"ends with accepts later suffix", rule.EndsWith(".test", ".example"), "luna.example", false, ""},
		{"ends with fail", rule.EndsWith(".test"), "luna.ch", true, "The name field must end with one of the following: .test."},
		{"ends with lists suffixes", rule.EndsWith(".test", ".example"), "luna.ch", true, "The name field must end with one of the following: .test, .example."},
		{"regex pass", rule.Regex(`^[a-z]{4}$`), "luna", false, ""},
		{"regex fail", rule.Regex(`^[a-z]{4}$`), "Luna", true, "The name field format is invalid."},
		{"regex matches substrings", rule.Regex(`un`), "luna", false, ""},
		{"not regex pass", rule.NotRegex(`^\d+$`), "luna", false, ""},
		{"not regex fail", rule.NotRegex(`^\d+$`), "1234", true, "The name field format is invalid."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			field := form{Name: test.value}
			errs := validate(t, &field, rule.Field(&field.Name, test.rule))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("name"))
			}
		})
	}
}

func TestFormatDirectAndEmptyValues(t *testing.T) {
	tests := []struct {
		name  string
		rule  validation.Rule
		value any
		ok    bool
	}{
		{"email rejects empty", rule.Email, "", false},
		{"email rejects non-string", rule.Email, 42, false},
		{"url rejects empty", rule.URL, "", false},
		{"url rejects non-string", rule.URL, 42, false},
		{"string accepts text", rule.String, "luna", true},
		{"string accepts defined string", rule.String, definedString("luna"), true},
		{"string rejects int", rule.String, 42, false},
		{"integer rejects nil", rule.Integer, nil, false},
		{"numeric rejects nil", rule.Numeric, nil, false},
		{"alpha accepts empty", rule.Alpha, "", true},
		{"alpha accepts defined string", rule.Alpha, definedString("luna"), true},
		{"alpha rejects non-string", rule.Alpha, 42, false},
		{"alpha num accepts empty", rule.AlphaNum, "", true},
		{"alpha num rejects underscore", rule.AlphaNum, "luna_2", false},
		{"alpha num rejects non-string", rule.AlphaNum, 42, false},
		{"alpha dash accepts empty", rule.AlphaDash, "", true},
		{"alpha dash rejects non-string", rule.AlphaDash, 42, false},
		{"lowercase accepts empty", rule.Lowercase, "", true},
		{"lowercase rejects non-string", rule.Lowercase, 42, false},
		{"uppercase accepts empty", rule.Uppercase, "", true},
		{"uppercase rejects non-string", rule.Uppercase, 42, false},
		{"starts with empty prefix accepts text", rule.StartsWith(""), "luna", true},
		{"starts with accepts defined string", rule.StartsWith("lu"), definedString("luna"), true},
		{"starts with rejects non-string", rule.StartsWith("l"), 42, false},
		{"starts with no prefixes rejects text", rule.StartsWith(), "luna", false},
		{"ends with empty suffix accepts text", rule.EndsWith(""), "luna", true},
		{"ends with accepts defined string", rule.EndsWith("na"), definedString("luna"), true},
		{"ends with rejects non-string", rule.EndsWith("a"), 42, false},
		{"ends with no suffixes rejects text", rule.EndsWith(), "luna", false},
		{"regex accepts defined string", rule.Regex(`^luna$`), definedString("luna"), true},
		{"regex rejects non-string", rule.Regex(`^luna$`), 42, false},
		{"not regex accepts defined string", rule.NotRegex(`^\d+$`), definedString("luna"), true},
		{"not regex rejects non-string", rule.NotRegex(`^\d+$`), 42, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.rule.Validate(context.Background(), validation.Field{Value: test.value})
			if test.ok {
				assert.NoError(t, err)
				return
			}
			assert.Error(t, err)
		})
	}
}

func TestFormatRegexInvalidPattern(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		rule validation.Rule
	}{
		{"regex", rule.Regex("[")},
		{"not regex", rule.NotRegex("[")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.NotPanics(t, func() {
				err := test.rule.Validate(ctx, validation.Field{Value: 42})
				assert.Error(t, err)
			})
			require.Panics(t, func() {
				_ = test.rule.Validate(ctx, validation.Field{Value: "luna"})
			})
		})
	}

	// Repeated validation exercises the compiled-pattern cache.
	compiled := rule.Regex(`^[a-z]{4}$`)
	require.NoError(t, compiled.Validate(ctx, validation.Field{Value: "luna"}))
	require.NoError(t, compiled.Validate(ctx, validation.Field{Value: "luna"}))
	negated := rule.NotRegex(`^\d+$`)
	require.NoError(t, negated.Validate(ctx, validation.Field{Value: "luna"}))
	require.Error(t, negated.Validate(ctx, validation.Field{Value: "1234"}))
}

type typedCode string

type typedCount int

type typedValues struct {
	Text    string         `json:"text"`
	Code    typedCode      `json:"code"`
	Count   typedCount     `json:"count"`
	Int     int            `json:"int"`
	Int8    int8           `json:"int8"`
	Int64   int64          `json:"int64"`
	Uint    uint           `json:"uint"`
	Float   float64        `json:"float"`
	Float32 float32        `json:"float32"`
	Bool    bool           `json:"bool"`
	Tags    []string       `json:"tags"`
	Pair    [2]int         `json:"pair"`
	Meta    map[string]int `json:"meta"`
}

func newTypedValues() *typedValues {
	return &typedValues{
		Text:    "luna",
		Code:    "luna",
		Count:   7,
		Int:     42,
		Int8:    8,
		Int64:   64,
		Uint:    4,
		Float:   1.5,
		Float32: 2.5,
		Bool:    true,
		Tags:    []string{"a"},
		Pair:    [2]int{1, 2},
		Meta:    map[string]int{"a": 1},
	}
}

func TestFormatTypedRules(t *testing.T) {
	f := newTypedValues()
	tests := []struct {
		name  string
		field validation.FieldRules
		fails bool
	}{
		{"string accepts text", rule.Field(&f.Text, rule.String), false},
		{"string accepts defined string", rule.Field(&f.Code, rule.String), false},
		{"string rejects int", rule.Field(&f.Int, rule.String), true},
		{"integer accepts int", rule.Field(&f.Int, rule.Integer), false},
		{"integer accepts defined int", rule.Field(&f.Count, rule.Integer), false},
		{"integer accepts int8", rule.Field(&f.Int8, rule.Integer), false},
		{"integer accepts int64", rule.Field(&f.Int64, rule.Integer), false},
		{"integer accepts uint", rule.Field(&f.Uint, rule.Integer), false},
		{"integer rejects float", rule.Field(&f.Float, rule.Integer), true},
		{"integer rejects string", rule.Field(&f.Text, rule.Integer), true},
		{"numeric accepts int", rule.Field(&f.Int, rule.Numeric), false},
		{"numeric accepts defined int", rule.Field(&f.Count, rule.Numeric), false},
		{"numeric accepts float64", rule.Field(&f.Float, rule.Numeric), false},
		{"numeric accepts float32", rule.Field(&f.Float32, rule.Numeric), false},
		{"numeric accepts uint", rule.Field(&f.Uint, rule.Numeric), false},
		{"numeric rejects numeric text", rule.Field(&f.Text, rule.Numeric), true},
		{"numeric rejects bool", rule.Field(&f.Bool, rule.Numeric), true},
		{"array accepts slice", rule.Field(&f.Tags, rule.Array), false},
		{"array accepts array", rule.Field(&f.Pair, rule.Array), false},
		{"array accepts map", rule.Field(&f.Meta, rule.Array), false},
		{"array rejects string", rule.Field(&f.Text, rule.Array), true},
		{"array rejects int", rule.Field(&f.Int, rule.Array), true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			errs := validate(t, f, test.field)
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
		})
	}
}
