package rule_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pwForm struct {
	Password string `json:"password"`
}

func TestPasswordRules(t *testing.T) {
	tests := []struct {
		name  string
		value string
		rules []validation.Rule
		fails bool
		want  []string
	}{
		{"default rejects short", "luna123", []validation.Rule{rule.Password}, true, []string{"The code field must be at least 8 characters."}},
		{"default accepts eight", "luna1234", []validation.Rule{rule.Password}, false, nil},
		{"zero value defaults to eight", "luna1234", []validation.Rule{rule.PasswordRule{}}, false, nil},
		{"zero value rejects short", "luna123", []validation.Rule{rule.PasswordRule{}}, true, []string{"The code field must be at least 8 characters."}},
		{"min override", "luna1234", []validation.Rule{rule.Password.Min(12)}, true, []string{"The code field must be at least 12 characters."}},
		{"min accepts exact length", "luna1234", []validation.Rule{rule.Password.Min(8)}, false, nil},
		{"max rejects over limit", "luna12345", []validation.Rule{rule.Password.Max(8)}, true, []string{"The code field must not be greater than 8 characters."}},
		{"max accepts at limit", "luna1234", []validation.Rule{rule.Password.Max(8)}, false, nil},
		{"max alone keeps minimum", "short", []validation.Rule{rule.Password.Max(10)}, true, []string{"The code field must be at least 8 characters."}},
		{"max zero removes upper bound", strings.Repeat("a", 100), []validation.Rule{rule.Password.Max(0)}, false, nil},
		{"letters rejects digits", "12345678", []validation.Rule{rule.Password.Letters()}, true, []string{"The code field must contain at least one letter."}},
		{"letters accepts letters", "lunapass", []validation.Rule{rule.Password.Letters()}, false, nil},
		{"letters accepts unicode", "密码测试密码测试", []validation.Rule{rule.Password.Letters()}, false, nil},
		{"numbers required", "lunapass!", []validation.Rule{rule.Password.Numbers()}, true, []string{"The code field must contain at least one number."}},
		{"numbers accepted", "lunapass1", []validation.Rule{rule.Password.Numbers()}, false, nil},
		{"numbers accept unicode digit", "lunapass١", []validation.Rule{rule.Password.Numbers()}, false, nil},
		{"mixed case required", "alllowercase", []validation.Rule{rule.Password.MixedCase()}, true, []string{"The code field must contain at least one uppercase and one lowercase letter."}},
		{"mixed requires uppercase", "ALLUPPERCASE", []validation.Rule{rule.Password.MixedCase()}, true, []string{"The code field must contain at least one uppercase and one lowercase letter."}},
		{"mixed accepts both", "MixedCase123", []validation.Rule{rule.Password.MixedCase().Numbers().Min(8)}, false, nil},
		{"symbols required", "lunapass", []validation.Rule{rule.Password.Symbols()}, true, []string{"The code field must contain at least one symbol."}},
		{"symbols accept punctuation", "lunapass!", []validation.Rule{rule.Password.Symbols()}, false, nil},
		{"symbols accept symbols", "lunapass+", []validation.Rule{rule.Password.Symbols()}, false, nil},
		{"symbols accept separators", "luna pass", []validation.Rule{rule.Password.Symbols()}, false, nil},
		{"message overrides failure", "short", []validation.Rule{rule.Password.Message("Use a stronger :attribute.")}, true, []string{"Use a stronger code."}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			field := form{Code: test.value}
			errs := validate(t, &field, rule.Field(&field.Code, test.rules...))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, test.want, errs.Messages("code"))
			}
		})
	}
}

func TestPasswordRuneLength(t *testing.T) {
	tests := []struct {
		name  string
		value string
		rule  rule.PasswordRule
		fails bool
	}{
		{"min counts runes", "密码密码", rule.Password.Min(8), true},
		{"min accepts eight runes", "密码测试abcd", rule.Password.Min(8), false},
		{"max counts runes at limit", "密码测试", rule.Password.Min(1).Max(4), false},
		{"max rejects extra rune", "密码测试a", rule.Password.Min(1).Max(4), true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := form{Code: test.value}
			errs := validate(t, &f, rule.Field(&f.Code, test.rule))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
		})
	}
}

func TestPasswordReportsAllFailures(t *testing.T) {
	f := form{Code: "abc"}
	errs := validate(t, &f, rule.Field(&f.Code,
		rule.Password.Min(10).Max(2).Letters().MixedCase().Numbers().Symbols(),
	))
	assert.Equal(t, []string{
		"The code field must be at least 10 characters.",
		"The code field must not be greater than 2 characters.",
		"The code field must contain at least one uppercase and one lowercase letter.",
		"The code field must contain at least one symbol.",
		"The code field must contain at least one number.",
	}, errs.Messages("code"))

	errs = validate(t, &f, rule.Field(&f.Code,
		rule.Password.Min(10).Max(2).Numbers().Message("Use a stronger :attribute."),
	))
	assert.Equal(t, []string{"Use a stronger code."}, errs.Messages("code"))
}

func TestPasswordFailureDetails(t *testing.T) {
	tests := []struct {
		name        string
		rule        validation.Rule
		value       string
		wantRule    string
		wantReplace map[string]string
	}{
		{"min failure", rule.Password.Min(12), "short", "min.string", map[string]string{"min": "12"}},
		{"max failure", rule.Password.Min(1).Max(2), "abc", "max.string", map[string]string{"max": "2"}},
		{"mixed failure", rule.Password.MixedCase(), "alllowercase", "password.mixed", nil},
		{"letters failure", rule.Password.Letters(), "12345678", "password.letters", nil},
		{"numbers failure", rule.Password.Numbers(), "lunapass!", "password.numbers", nil},
		{"symbols failure", rule.Password.Symbols(), "lunapass", "password.symbols", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			failure := requireFailure(t, test.rule, validation.Field{Value: test.value})
			assert.Equal(t, test.wantRule, failure.Rule)
			assert.Equal(t, test.wantReplace, failure.Replace)
			assert.Empty(t, failure.Message)
		})
	}

	testsMin := []struct {
		name string
		rule rule.PasswordRule
		want string
	}{
		{"min zero clamps to one", rule.Password.Min(0), "1"},
		{"min negative clamps to one", rule.Password.Min(-5), "1"},
	}
	for _, test := range testsMin {
		t.Run(test.name, func(t *testing.T) {
			failure := requireFailure(t, test.rule, validation.Field{Value: ""})
			assert.Equal(t, "min.string", failure.Rule)
			assert.Equal(t, map[string]string{"min": test.want}, failure.Replace)
		})
	}

	assert.NoError(t, rule.Password.Min(1).Max(-3).Validate(context.Background(), validation.Field{Value: "abc"}))
}

func TestPasswordNonStringAndMessages(t *testing.T) {
	type numericForm struct {
		Count int `json:"count"`
	}
	f := numericForm{Count: 12345678}
	errs := validate(t, &f, rule.Field(&f.Count, rule.Password))
	assert.Equal(t, []string{"The count field must be a string."}, errs.Messages("count"))

	errs = validate(t, &f, rule.Field(&f.Count, rule.Password.Message("bad :attribute")))
	assert.Equal(t, []string{"bad count"}, errs.Messages("count"))

	failure := requireFailure(t, rule.Password.Message("bad password"), validation.Field{Value: 123})
	assert.Equal(t, "string", failure.Rule)
	assert.Equal(t, "bad password", failure.Message)
	assert.Nil(t, failure.Replace)
}

func TestPasswordBuildersAreImmutable(t *testing.T) {
	base := rule.Password.Min(10)
	derived := base.Max(12).Numbers()
	ctx := context.Background()

	require.NoError(t, base.Validate(ctx, validation.Field{Value: "abcdefghij"}))
	require.Error(t, derived.Validate(ctx, validation.Field{Value: "abcdefghij"}))
	require.NoError(t, derived.Validate(ctx, validation.Field{Value: "abcdefghij1"}))
	require.NoError(t, rule.Password.Validate(ctx, validation.Field{Value: "luna1234"}))
}

func TestPasswordOptionalAndMetadata(t *testing.T) {
	f := pwForm{}
	errs := validate(t, &f, rule.Field(&f.Password, rule.Password.Min(12)))
	assert.False(t, errs.Any(), "errors: %v", errs)

	assert.False(t, rule.Password.Implicit())
	assert.False(t, rule.Password.Bail())
	assert.False(t, rule.Password.Min(12).Numbers().Symbols().Implicit())
	assert.False(t, rule.Password.Min(12).Numbers().Symbols().Bail())
}
