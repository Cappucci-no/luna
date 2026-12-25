package validation_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type emptyMultiError struct{}

func (emptyMultiError) Error() string   { return "empty multi" }
func (emptyMultiError) Unwrap() []error { return nil }

func TestErrorsMarshalJSON(t *testing.T) {
	u := &storeUser{}
	errs := validate(t, u)
	data, err := json.Marshal(errs)
	require.NoError(t, err)
	assert.Equal(t, `{"name":["The name field is required."],"email":["The email field is required."],"age":["The age field must be at least 18."],"password":["The password field is required."]}`, string(data))

	var decoded map[string][]string
	require.NoError(t, json.Unmarshal(data, &decoded))
	assert.Equal(t, map[string][]string{
		"name":     {"The name field is required."},
		"email":    {"The email field is required."},
		"age":      {"The age field must be at least 18."},
		"password": {"The password field is required."},
	}, decoded)
}

func TestFailureError(t *testing.T) {
	tests := []struct {
		name    string
		failure *validation.Failure
		want    string
	}{
		{name: "explicit message", failure: &validation.Failure{Rule: "required", Message: "custom message"}, want: "custom message"},
		{name: "fallback names rule", failure: &validation.Failure{Rule: "required"}, want: "the required rule failed"},
		{name: "fallback custom rule", failure: &validation.Failure{Rule: "reserved"}, want: "the reserved rule failed"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, test.failure.Error())
		})
	}
}

func TestErrorsCollection(t *testing.T) {
	var errs validation.Errors
	assert.False(t, errs.Any())
	assert.Equal(t, "validation failed", errs.Error())
	assert.Nil(t, errs.Messages("name"))

	errs.Add("name", "first")
	errs.Add("email", "bad")
	errs.Add("name", "second")
	assert.Equal(t, validation.Errors{
		{Field: "name", Messages: []string{"first", "second"}},
		{Field: "email", Messages: []string{"bad"}},
	}, errs)
	assert.True(t, errs.Any())
	assert.Equal(t, "validation failed: name", errs.Error())
	assert.Equal(t, []string{"first", "second"}, errs.Messages("name"))
	assert.Nil(t, errs.Messages("missing"))
}

func TestValidatePanicsOnNilTarget(t *testing.T) {
	want := fmt.Sprintf("validation: Validate requires a non-nil pointer, not nil %T", (*storeUser)(nil))
	assert.PanicsWithValue(t, want, func() {
		validation.Validate[storeUser](t.Context(), nil)
	})
}

func TestValidatorRejectsInvalidTargets(t *testing.T) {
	n := 1
	user := &storeUser{}
	var nilUser *storeUser
	tests := []struct {
		name   string
		target any
		want   string
	}{
		{name: "missing target", target: nil, want: "validation: Input.Target is required"},
		{
			name:   "non-pointer struct",
			target: storeUser{},
			want:   fmt.Sprintf("validation: target must be a non-nil pointer to a struct, not %T", storeUser{}),
		},
		{
			name:   "typed nil struct pointer",
			target: nilUser,
			want:   fmt.Sprintf("validation: target must be a non-nil pointer to a struct, not %T", nilUser),
		},
		{
			name:   "pointer to int",
			target: &n,
			want:   fmt.Sprintf("validation: target must be a non-nil pointer to a struct, not %T", &n),
		},
		{
			name:   "pointer to struct pointer",
			target: &user,
			want:   fmt.Sprintf("validation: target must be a non-nil pointer to a struct, not %T", &user),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			failed, err := (validation.Validator{}).Validate(t.Context(), validation.Input{Target: test.target})
			assert.Nil(t, failed)
			assert.EqualError(t, err, test.want)
		})
	}
}

func TestValidateCollectsUniqueMessages(t *testing.T) {
	in := &simpleForm{Name: "ab"}
	errs, err := validation.Validate(t.Context(), in,
		rule.Field(&in.Name, rule.Min(5), rule.Max(1), rule.Max(1)),
		rule.Field(&in.Name, rule.Max(1)),
	)
	require.NoError(t, err)
	require.Len(t, errs, 1)
	assert.Equal(t, []string{
		"The name field must be at least 5 characters.",
		"The name field must not be greater than 1 characters.",
	}, errs.Messages("name"))
}

func TestBailStopsAfterFirstFailureOnScalar(t *testing.T) {
	in := &simpleForm{Name: "ab"}
	errs, err := validation.Validate(t.Context(), in,
		rule.Field(&in.Name, rule.Bail, rule.Min(5), rule.Max(1)),
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"The name field must be at least 5 characters."}, errs.Messages("name"))
}

func TestRuleExecutionErrors(t *testing.T) {
	tests := []struct {
		name         string
		run          func(validation.Field) error
		wantMessages []string
		wantErr      string
	}{
		{
			name:    "plain hard error",
			run:     func(validation.Field) error { return errors.New("boom") },
			wantErr: "validation: name: boom",
		},
		{
			name: "wrapped single failure",
			run: func(field validation.Field) error {
				return fmt.Errorf("outer: %w", field.Fail("custom", "wrapped failure", nil))
			},
			wantMessages: []string{"wrapped failure"},
		},
		{
			name: "joined failures",
			run: func(field validation.Field) error {
				return errors.Join(field.Fail("first", "first failure", nil), field.Fail("second", "second failure", nil))
			},
			wantMessages: []string{"first failure", "second failure"},
		},
		{
			name: "joined wrapped failures",
			run: func(field validation.Field) error {
				return errors.Join(
					fmt.Errorf("outer: %w", field.Fail("first", "first failure", nil)),
					field.Fail("second", "second failure", nil),
				)
			},
			wantMessages: []string{"first failure", "second failure"},
		},
		{
			name: "joined hard error",
			run: func(field validation.Field) error {
				return errors.Join(field.Fail("first", "first failure", nil), errors.New("boom"))
			},
			wantErr: "validation: name: first failure\nboom",
		},
		{
			name:    "empty multi error",
			run:     func(validation.Field) error { return emptyMultiError{} },
			wantErr: "validation: name: empty multi",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			in := &simpleForm{Name: "luna"}
			errs, err := validation.Validate(t.Context(), in,
				rule.Field(&in.Name, rule.Func(func(_ context.Context, field validation.Field) error {
					return test.run(field)
				})),
			)
			if test.wantErr != "" {
				assert.Nil(t, errs)
				assert.EqualError(t, err, test.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.wantMessages, errs.Messages("name"))
		})
	}
}

func TestValidationStopsAtMaxError(t *testing.T) {
	type many struct {
		Tags []string `json:"tags"`
	}
	in := &many{Tags: make([]string, validation.MaxError+2)}
	errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Tags, rule.Each(rule.Required)))
	require.NoError(t, err)
	assert.Equal(t, 128, validation.MaxError)
	require.Len(t, errs, validation.MaxError)
	assert.Equal(t, []string{"The tags.0 field is required."}, errs.Messages("tags.0"))
	assert.Equal(t, []string{"The tags.127 field is required."}, errs.Messages("tags.127"))
	assert.Nil(t, errs.Messages("tags.128"))
	assert.Nil(t, errs.Messages("tags.129"))
}

func TestWildcardExpandsNestedCollections(t *testing.T) {
	type matrix struct {
		Values [][]int `json:"values"`
	}
	in := &matrix{Values: [][]int{{1, 20}, {3}}}
	errs, err := validation.Validate(t.Context(), in,
		rule.Field(&in.Values, rule.Each(rule.Each(rule.Min(10)).Label("cell")).Label("row")),
	)
	require.NoError(t, err)
	require.Len(t, errs, 2)
	want := []string{"The cell field must be at least 10."}
	assert.Equal(t, want, errs.Messages("values.0.0"))
	assert.Nil(t, errs.Messages("values.0.1"))
	assert.Equal(t, want, errs.Messages("values.1.0"))
}

func TestValidatorPassesContextToRules(t *testing.T) {
	type key struct{}
	ctx := context.WithValue(t.Context(), key{}, "context value")
	in := &simpleForm{Name: "luna"}
	called := false
	errs, err := validation.Validate(ctx, in, rule.Field(&in.Name, rule.Func(func(ctx context.Context, _ validation.Field) error {
		called = true
		assert.Equal(t, "context value", ctx.Value(key{}))
		return nil
	})))
	require.NoError(t, err)
	assert.True(t, called)
	assert.Empty(t, errs)
}
