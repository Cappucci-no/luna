package validation_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

func (u *storeUser) Rules() validation.Rules {
	return validation.For(u,
		rule.Field(&u.Name, rule.Required, rule.Max(20)),
		rule.Field(&u.Email, rule.Required, rule.Email),
		rule.Field(&u.Age, rule.Min(18)),
		rule.Field(&u.Tags, rule.Each(rule.Required, rule.Max(10))),
		rule.Field(&u.Password, rule.Required, rule.Confirmed()),
	)
}

type taggedFields struct {
	Explicit    string `json:"explicit_name"`
	Renamed     string `json:"renamed,omitempty"`
	NameOnly    string `json:",omitempty"`
	DefaultName string
	Ignored     string `json:"-"`
}

type address struct {
	City string `json:"city"`
}

type account struct {
	Profile address `json:"profile"`
}

type pointerAccount struct {
	Profile *address `json:"profile"`
}

type rawField struct {
	ptr   any
	rules []validation.Rule
}

func (r rawField) FieldSpec() (any, []validation.Rule, string, string) {
	return r.ptr, r.rules, "", ""
}

type textValue struct {
	Pad byte
	Raw string
}

func (*textValue) UnmarshalText([]byte) error { return nil }

type jsonValue struct {
	Pad byte
	Raw string
}

func (jsonValue) MarshalJSON() ([]byte, error) { return []byte(`""`), nil }

type scalarHolder struct {
	Text textValue `json:"text"`
	JSON jsonValue `json:"json"`
}

type simpleForm struct {
	Name string `json:"name"`
}

type arrayForm struct {
	Values [2]int `json:"values"`
}

type badEachScalar struct {
	Name string `json:"name"`
}

type badEachMap struct {
	Values map[int]string `json:"values"`
}

type credentials struct {
	Password             string `json:"password"`
	PasswordConfirmation string `json:"password_confirmation"`
}

func TestPassesValid(t *testing.T) {
	type form struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	f := &form{Name: "Ada", Email: "ada@example.com"}
	errs, err := validation.Validate(t.Context(), f,
		rule.Field(&f.Name, rule.Required, rule.Max(20)),
		rule.Field(&f.Email, rule.Required, rule.Email),
	)
	require.NoError(t, err)
	assert.Empty(t, errs)
}

func TestRequiredAndMax(t *testing.T) {
	tests := []struct {
		name string
		user *storeUser
		path string
		want []string
	}{
		{
			name: "missing name",
			user: &storeUser{Email: "ada@example.com"},
			path: "name",
			want: []string{"The name field is required."},
		},
		{
			name: "missing email",
			user: &storeUser{Name: "Ada"},
			path: "email",
			want: []string{"The email field is required."},
		},
		{
			name: "missing password",
			user: &storeUser{Name: "Ada", Email: "ada@example.com"},
			path: "password",
			want: []string{"The password field is required."},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			errs := validate(t, test.user)
			assert.Equal(t, test.want, errs.Messages(test.path))
		})
	}
}

func TestMaxMessageUsesAttributeAndBound(t *testing.T) {
	u := &storeUser{Name: "this-name-is-way-too-long", Email: "ada@example.com"}
	errs := validate(t, u)
	assert.Equal(t, []string{"The name field must not be greater than 20 characters."}, errs.Messages("name"))
}

func TestEmailInvalid(t *testing.T) {
	u := &storeUser{Name: "Ada", Email: "not-an-email"}
	errs := validate(t, u)
	assert.Equal(t, []string{"The email field must be a valid email address."}, errs.Messages("email"))
}

func TestMinNumeric(t *testing.T) {
	u := &storeUser{Name: "Ada", Email: "ada@example.com", Age: 10}
	errs := validate(t, u)
	assert.Equal(t, []string{"The age field must be at least 18."}, errs.Messages("age"))
}

func TestEachExpandsList(t *testing.T) {
	u := &storeUser{Name: "Ada", Email: "ada@example.com", Age: 30, Tags: []string{"ok", ""}}
	errs := validate(t, u)
	assert.Equal(t, []string{"The tags.1 field is required."}, errs.Messages("tags.1"))
}

func TestCustomMessageAndLabel(t *testing.T) {
	type form struct {
		Title string `json:"title"`
	}
	f := &form{}
	errs, err := validation.Validate(t.Context(), f,
		rule.Field(&f.Title, rule.Required.Message("Add a :attribute.")).Label("headline"),
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"Add a headline."}, errs.Messages("title"))
}

func TestCustomFuncRule(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  []string
	}{
		{name: "reserved", value: "admin", want: []string{"The username is reserved."}},
		{name: "allowed", value: "luna"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			type form struct {
				Username string `json:"username"`
			}
			f := &form{Username: test.value}
			errs, err := validation.Validate(t.Context(), f, rule.Field(&f.Username, rule.Func(func(_ context.Context, field validation.Field) error {
				if s, _ := field.String(); s == "admin" {
					return field.Fail("reserved", "The :attribute is reserved.", nil)
				}
				return nil
			})))
			require.NoError(t, err)
			assert.Equal(t, test.want, errs.Messages("username"))
		})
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
		require.NoError(b, err)
		require.False(b, failed.Any(), failed)
	}
}

func TestBailAppliesToEachItemRegardlessOfRuleOrder(t *testing.T) {
	tests := []struct {
		name  string
		rules []validation.Rule
	}{
		{name: "bail last", rules: []validation.Rule{rule.Min(3), rule.Email, rule.Bail}},
		{name: "bail first", rules: []validation.Rule{rule.Bail, rule.Min(3), rule.Email}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input := &storeUser{Tags: []string{"a", "b"}}
			v := validation.Validator{Rules: validation.For(input, rule.Field(&input.Tags, rule.Each(test.rules...)))}
			for range 2 {
				failed, err := v.Validate(t.Context(), validation.Input{Target: input})
				require.NoError(t, err)
				require.Len(t, failed, 2)
				for i, path := range []string{"tags.0", "tags.1"} {
					assert.Equal(t, []string{fmt.Sprintf("The tags.%d field must be at least 3 characters.", i)}, failed.Messages(path))
				}
			}
		})
	}
}

func TestPartialInputLeavesOmittedFieldsAlone(t *testing.T) {
	input := &storeUser{}
	failed, err := (validation.Validator{}).Validate(t.Context(), validation.Input{
		Target: input,
		Data:   map[string]any{"email": "invalid"},
	})
	require.NoError(t, err)
	require.Len(t, failed, 1)
	assert.Equal(t, []string{"The email field must be a valid email address."}, failed.Messages("email"))
}

func TestExplicitEmptyRulesOverrideProvider(t *testing.T) {
	input := &storeUser{}
	v := validation.Validator{Rules: validation.For(input)}
	failed, err := v.Validate(t.Context(), validation.Input{Target: input})
	require.NoError(t, err)
	assert.Empty(t, failed)
}

func TestForPanicsOnInvalidTargets(t *testing.T) {
	n := 1
	var nilUser *storeUser
	tests := []struct {
		name string
		run  func()
		want string
	}{
		{
			name: "nil int pointer",
			run:  func() { validation.For[int](nil) },
			want: fmt.Sprintf("validation: For requires a non-nil pointer to a struct, not %T", (*int)(nil)),
		},
		{
			name: "typed nil user pointer",
			run:  func() { validation.For(nilUser) },
			want: fmt.Sprintf("validation: For requires a non-nil pointer to a struct, not %T", nilUser),
		},
		{
			name: "pointer to scalar",
			run:  func() { validation.For(&n) },
			want: fmt.Sprintf("validation: For requires a pointer to a struct, not %T", &n),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, test.want, test.run)
		})
	}
}

func TestForSkipsNilFieldRules(t *testing.T) {
	in := &taggedFields{}
	errs, err := validation.Validate(t.Context(), in, nil, rule.Field(&in.Explicit, rule.Required))
	require.NoError(t, err)
	require.Len(t, errs, 1)
	assert.Equal(t, []string{"The explicit name field is required."}, errs.Messages("explicit_name"))
}

func TestForIndexesJSONFieldNames(t *testing.T) {
	in := &taggedFields{}
	errs, err := validation.Validate(t.Context(), in,
		rule.Field(&in.Explicit, rule.Required),
		rule.Field(&in.Renamed, rule.Required),
		rule.Field(&in.NameOnly, rule.Required),
		rule.Field(&in.DefaultName, rule.Required),
	)
	require.NoError(t, err)
	require.Len(t, errs, 4)
	assert.Equal(t, []string{"The explicit name field is required."}, errs.Messages("explicit_name"))
	assert.Equal(t, []string{"The renamed field is required."}, errs.Messages("renamed"))
	assert.Equal(t, []string{"The name only field is required."}, errs.Messages("NameOnly"))
	assert.Equal(t, []string{"The default name field is required."}, errs.Messages("DefaultName"))
	assert.PanicsWithValue(t,
		fmt.Sprintf("validation: field pointer of type %T does not point to an exported, json-tagged field of %T", &in.Ignored, *in),
		func() { validation.For(in, rule.Field(&in.Ignored, rule.Required)) },
	)
}

func TestForIndexesNestedStructs(t *testing.T) {
	in := &account{}
	errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Profile.City, rule.Required))
	require.NoError(t, err)
	require.Len(t, errs, 1)
	assert.Equal(t, []string{"The profile.city field is required."}, errs.Messages("profile.city"))
}

func TestForRejectsReferencesThroughPointerStruct(t *testing.T) {
	in := &pointerAccount{Profile: &address{}}
	want := fmt.Sprintf("validation: cannot reference a field through pointer field %T.profile; guard with rule.When", *in)
	assert.PanicsWithValue(t, want, func() {
		validation.For(in, rule.Field(&in.Profile.City, rule.Required))
	})
}

func TestForRejectsInvalidFieldReferences(t *testing.T) {
	in := &taggedFields{}
	other := &taggedFields{}
	var nilInt *int
	tests := []struct {
		name  string
		entry validation.FieldRules
		want  string
	}{
		{
			name:  "nil interface pointer",
			entry: rawField{rules: []validation.Rule{rule.Required}},
			want:  fmt.Sprintf("validation: field reference on %T cannot be nil", *in),
		},
		{
			name:  "non-pointer",
			entry: rawField{ptr: "pointless", rules: []validation.Rule{rule.Required}},
			want:  fmt.Sprintf("validation: field reference on %T must be a non-nil pointer, not %T", *in, "pointless"),
		},
		{
			name:  "nil typed pointer",
			entry: rule.Field(nilInt, rule.Required),
			want:  fmt.Sprintf("validation: field reference on %T must be a non-nil pointer, not %T", *in, nilInt),
		},
		{
			name:  "foreign pointer",
			entry: rule.Field(&other.Explicit, rule.Required),
			want:  fmt.Sprintf("validation: field pointer of type %T does not point to an exported, json-tagged field of %T", &other.Explicit, *in),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, test.want, func() { validation.For(in, test.entry) })
		})
	}
}

func TestForSkipsTraversalOfScalarStructs(t *testing.T) {
	in := &scalarHolder{}
	assert.NotPanics(t, func() {
		_ = validation.For(in, rule.Field(&in.Text, rule.Required), rule.Field(&in.JSON, rule.Required))
	})
	want := fmt.Sprintf("validation: field pointer of type %T does not point to an exported, json-tagged field of %T", (*string)(nil), *in)
	tests := []struct {
		name string
		run  func()
	}{
		{name: "text unmarshaler", run: func() { validation.For(in, rule.Field(&in.Text.Raw, rule.Required)) }},
		{name: "json marshaler", run: func() { validation.For(in, rule.Field(&in.JSON.Raw, rule.Required)) }},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, want, test.run)
		})
	}
}

func TestWhenGroupIsExpanded(t *testing.T) {
	tests := []struct {
		name  string
		value string
		cond  bool
		want  []string
	}{
		{name: "enabled missing", value: "", cond: true, want: []string{"The name field is required."}},
		{name: "disabled skipped", value: "", cond: false},
		{name: "enabled satisfied", value: "luna", cond: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			in := &simpleForm{Name: test.value}
			errs, err := validation.Validate(t.Context(), in,
				rule.Field(&in.Name, rule.When(test.cond, rule.Required, rule.Min(3))),
			)
			require.NoError(t, err)
			assert.Equal(t, test.want, errs.Messages("name"))
		})
	}
}

func TestEachSupportsArraysAndLabels(t *testing.T) {
	in := &arrayForm{Values: [2]int{1, 2}}
	errs, err := validation.Validate(t.Context(), in,
		rule.Field(&in.Values, rule.Each(rule.Min(10)).Label("score")),
	)
	require.NoError(t, err)
	require.Len(t, errs, 2)
	want := []string{"The score field must be at least 10."}
	assert.Equal(t, want, errs.Messages("values.0"))
	assert.Equal(t, want, errs.Messages("values.1"))
}

func TestEachPanicsOnUnsupportedFields(t *testing.T) {
	scalar := &badEachScalar{}
	mapping := &badEachMap{}
	tests := []struct {
		name string
		run  func()
		want string
	}{
		{
			name: "scalar",
			run:  func() { validation.For(scalar, rule.Field(&scalar.Name, rule.Each(rule.Required))) },
			want: "validation: rule.Each on name requires a slice, array, or map field, not string",
		},
		{
			name: "map with non-string key",
			run:  func() { validation.For(mapping, rule.Field(&mapping.Values, rule.Each(rule.Required))) },
			want: "validation: rule.Each on values requires a slice, array, or map field, not map[int]string",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithValue(t, test.want, test.run)
		})
	}
}

func TestFieldReferenceRulesResolveAcrossFields(t *testing.T) {
	tests := []struct {
		name     string
		password string
		confirm  string
		want     []string
	}{
		{name: "matching", password: "secret", confirm: "secret"},
		{name: "mismatch", password: "secret", confirm: "other", want: []string{"The password field confirmation does not match."}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			in := &credentials{Password: test.password, PasswordConfirmation: test.confirm}
			errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Password, rule.Confirmed()))
			require.NoError(t, err)
			assert.Equal(t, test.want, errs.Messages("password"))
		})
	}
}

func validate(t *testing.T, u *storeUser) validation.Errors {
	t.Helper()
	errs, err := validation.Validate(t.Context(), u)
	require.NoError(t, err)
	return errs
}
