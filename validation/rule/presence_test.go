package rule_test

import (
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
)

func TestPresenceRules(t *testing.T) {
	tests := []struct {
		name  string
		value string
		rule  validation.Rule
		fails bool
		want  string
	}{
		{"required blank", "", rule.Required, true, "The name field is required."},
		{"required whitespace", "   ", rule.Required, true, "The name field is required."},
		{"required set", "luna", rule.Required, false, ""},
		{"present blank", "", rule.Present, true, "The name field must be present."},
		{"present whitespace", "  ", rule.Present, true, "The name field must be present."},
		{"present set", "luna", rule.Present, false, ""},
		{"filled blank skips", "", rule.Filled, false, ""},
		{"filled whitespace skips", "  ", rule.Filled, false, ""},
		{"filled set", "luna", rule.Filled, false, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			field := form{Name: test.value, Code: test.value}
			errs := validate(t, &field, rule.Field(&field.Name, test.rule))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("name"))
			}
		})
	}

	assert.True(t, rule.Required.Implicit())
	assert.True(t, rule.Present.Implicit())
	assert.False(t, rule.Filled.Implicit())
	assert.True(t, rule.Accepted.Implicit())
	assert.True(t, rule.Declined.Implicit())

	failure := requireFailure(t, rule.Filled, validation.Field{Present: false})
	assert.Equal(t, "filled", failure.Rule)
	assert.Empty(t, failure.Message)
}

func TestAcceptedAndDeclined(t *testing.T) {
	type answer struct {
		Value any `json:"value"`
	}
	tests := []struct {
		name  string
		rule  validation.Rule
		value any
		fails bool
		want  string
	}{
		{"accepted bool true", rule.Accepted, true, false, ""},
		{"accepted bool false", rule.Accepted, false, true, "The value field must be accepted."},
		{"accepted yes", rule.Accepted, "yes", false, ""},
		{"accepted on", rule.Accepted, "on", false, ""},
		{"accepted string one", rule.Accepted, "1", false, ""},
		{"accepted true text", rule.Accepted, "true", false, ""},
		{"accepted empty text", rule.Accepted, "", true, "The value field must be accepted."},
		{"accepted no", rule.Accepted, "no", true, "The value field must be accepted."},
		{"accepted off", rule.Accepted, "off", true, "The value field must be accepted."},
		{"accepted string zero", rule.Accepted, "0", true, "The value field must be accepted."},
		{"accepted false text", rule.Accepted, "false", true, "The value field must be accepted."},
		{"accepted is case-sensitive", rule.Accepted, "YES", true, "The value field must be accepted."},
		{"accepted rejects padded text", rule.Accepted, " true ", true, "The value field must be accepted."},
		{"accepted rejects leading zero text", rule.Accepted, "01", true, "The value field must be accepted."},
		{"accepted int one", rule.Accepted, 1, false, ""},
		{"accepted int64 one", rule.Accepted, int64(1), false, ""},
		{"accepted uint one", rule.Accepted, uint(1), false, ""},
		{"accepted float one", rule.Accepted, 1.0, false, ""},
		{"accepted float32 one", rule.Accepted, float32(1), false, ""},
		{"accepted int zero", rule.Accepted, 0, true, "The value field must be accepted."},
		{"accepted int two", rule.Accepted, 2, true, "The value field must be accepted."},
		{"accepted negative", rule.Accepted, -1, true, "The value field must be accepted."},
		{"accepted fraction", rule.Accepted, 1.5, true, "The value field must be accepted."},
		{"accepted rejects unsupported types", rule.Accepted, []string{"yes"}, true, "The value field must be accepted."},

		{"declined bool false", rule.Declined, false, false, ""},
		{"declined bool true", rule.Declined, true, true, "The value field must be declined."},
		{"declined no", rule.Declined, "no", false, ""},
		{"declined off", rule.Declined, "off", false, ""},
		{"declined string zero", rule.Declined, "0", false, ""},
		{"declined false text", rule.Declined, "false", false, ""},
		{"declined rejects empty text", rule.Declined, "", true, "The value field must be declined."},
		{"declined yes", rule.Declined, "yes", true, "The value field must be declined."},
		{"declined on", rule.Declined, "on", true, "The value field must be declined."},
		{"declined string one", rule.Declined, "1", true, "The value field must be declined."},
		{"declined true text", rule.Declined, "true", true, "The value field must be declined."},
		{"declined is case-sensitive", rule.Declined, "NO", true, "The value field must be declined."},
		{"declined rejects padded text", rule.Declined, " false ", true, "The value field must be declined."},
		{"declined int zero", rule.Declined, 0, false, ""},
		{"declined int64 zero", rule.Declined, int64(0), false, ""},
		{"declined float zero", rule.Declined, 0.0, false, ""},
		{"declined float32 zero", rule.Declined, float32(0), false, ""},
		{"declined int one", rule.Declined, 1, true, "The value field must be declined."},
		{"declined negative", rule.Declined, -1, true, "The value field must be declined."},
		{"declined fraction", rule.Declined, 0.5, true, "The value field must be declined."},
		{"declined rejects unsupported types", rule.Declined, []string{"no"}, true, "The value field must be declined."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := answer{Value: test.value}
			errs := validate(t, &f, rule.Field(&f.Value, test.rule))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("value"))
			}
		})
	}

	for _, r := range []validation.Rule{rule.Accepted, rule.Declined} {
		failure := requireFailure(t, r, validation.Field{Value: "maybe"})
		assert.Empty(t, failure.Message)
		assert.Nil(t, failure.Replace)
	}
}
