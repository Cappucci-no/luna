package validation_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
)

type inspect struct {
	seen   validation.Field
	reject bool
}

func (i *inspect) Validate(_ context.Context, field validation.Field) error {
	i.seen = field
	if i.reject {
		return field.Fail("inspect", "custom failure: :value", map[string]string{"value": field.Path})
	}

	return nil
}

type namedText string

type fieldKinds struct {
	Name   string         `json:"name"`
	Named  namedText      `json:"named"`
	Active bool           `json:"active"`
	Score  float64        `json:"score"`
	Count  uint8          `json:"count"`
	Tags   []string       `json:"tags"`
	Values [2]int         `json:"values"`
	Lookup map[string]int `json:"lookup"`
	Ref    *int           `json:"ref"`
	Blob   struct{}       `json:"blob"`
}

type testUpload struct {
	name        string
	size        int64
	contentType string
	extension   string
}

func (u testUpload) Name() string        { return u.name }
func (u testUpload) Size() int64         { return u.size }
func (u testUpload) ContentType() string { return u.contentType }
func (u testUpload) Extension() string   { return u.extension }

func TestFieldReportsValueKindAndLabel(t *testing.T) {
	type input struct {
		Age int `json:"age"`
	}

	in := input{Age: 42}
	check := &inspect{}
	errs, err := validation.Validate(t.Context(), &in, rule.Field(&in.Age, check))
	require.NoError(t, err)
	assert.Empty(t, errs)
	assert.Equal(t, "age", check.seen.Path)
	assert.Equal(t, "age", check.seen.Label())
	assert.Equal(t, validation.KindNumeric, check.seen.Kind())
	value, ok := check.seen.Int()
	assert.True(t, ok)
	assert.Equal(t, int64(42), value)
	_, ok = check.seen.String()
	assert.False(t, ok)
}

func TestFieldKinds(t *testing.T) {
	n := 7
	tests := []struct {
		name  string
		setup func(*fieldKinds, *inspect) validation.FieldRules
		want  validation.Kind
	}{
		{
			name:  "string",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Name, check) },
			want:  validation.KindString,
		},
		{
			name:  "defined string",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Named, check) },
			want:  validation.KindString,
		},
		{
			name:  "unrecognized defaults to string",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Active, check) },
			want:  validation.KindString,
		},
		{
			name:  "float numeric",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Score, check) },
			want:  validation.KindNumeric,
		},
		{
			name:  "unsigned numeric",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Count, check) },
			want:  validation.KindNumeric,
		},
		{
			name:  "slice array",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Tags, check) },
			want:  validation.KindArray,
		},
		{
			name:  "fixed array",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Values, check) },
			want:  validation.KindArray,
		},
		{
			name:  "map array",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Lookup, check) },
			want:  validation.KindArray,
		},
		{
			name:  "pointer numeric",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Ref, check) },
			want:  validation.KindNumeric,
		},
		{
			name:  "struct defaults to string",
			setup: func(in *fieldKinds, check *inspect) validation.FieldRules { return rule.Field(&in.Blob, check) },
			want:  validation.KindString,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			in := &fieldKinds{
				Name:   "luna",
				Named:  "named",
				Active: true,
				Score:  1.5,
				Count:  3,
				Tags:   []string{"one"},
				Values: [2]int{1, 2},
				Lookup: map[string]int{"one": 1},
				Ref:    &n,
			}
			check := &inspect{}
			errs, err := validation.Validate(t.Context(), in, test.setup(in, check))
			require.NoError(t, err)
			assert.Empty(t, errs)
			assert.Equal(t, test.want, check.seen.Kind())
		})
	}
}

func TestFieldValueAccessors(t *testing.T) {
	alias := "alias"
	tests := []struct {
		name          string
		value         any
		wantString    string
		wantStringOK  bool
		wantNumeric   float64
		wantNumericOK bool
		wantInt       int64
		wantIntOK     bool
		wantLen       int
		wantLenOK     bool
	}{
		{name: "string", value: "héllo", wantString: "héllo", wantStringOK: true, wantLen: 5, wantLenOK: true},
		{name: "defined string", value: namedText("luna"), wantString: "luna", wantStringOK: true, wantLen: 4, wantLenOK: true},
		{name: "unicode string", value: "你好", wantString: "你好", wantStringOK: true, wantLen: 2, wantLenOK: true},
		{name: "signed integer", value: int16(-4), wantNumeric: -4, wantNumericOK: true, wantInt: -4, wantIntOK: true},
		{name: "unsigned integer", value: uint8(8), wantNumeric: 8, wantNumericOK: true, wantInt: 8, wantIntOK: true},
		{name: "float", value: float32(1.5), wantNumeric: 1.5, wantNumericOK: true},
		{name: "slice", value: []int{1, 2, 3}, wantLen: 3, wantLenOK: true},
		{name: "array", value: [2]string{"a", "b"}, wantLen: 2, wantLenOK: true},
		{name: "map", value: map[string]int{"a": 1}, wantLen: 1, wantLenOK: true},
		{name: "pointer to string", value: &alias},
		{name: "boolean", value: true},
		{name: "nil", value: nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			field := validation.Field{Value: test.value}
			gotString, ok := field.String()
			assert.Equal(t, test.wantString, gotString)
			assert.Equal(t, test.wantStringOK, ok)
			gotNumeric, ok := field.Numeric()
			assert.Equal(t, test.wantNumeric, gotNumeric)
			assert.Equal(t, test.wantNumericOK, ok)
			gotInt, ok := field.Int()
			assert.Equal(t, test.wantInt, gotInt)
			assert.Equal(t, test.wantIntOK, ok)
			gotLen, ok := field.Len()
			assert.Equal(t, test.wantLen, gotLen)
			assert.Equal(t, test.wantLenOK, ok)
		})
	}
}

func TestFieldLabel(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "plain", path: "age", want: "age"},
		{name: "camel case", path: "firstName", want: "first name"},
		{name: "snake case", path: "first_name", want: "first name"},
		{name: "indexed path", path: "items.0.name", want: "items.0.name"},
		{name: "twenty digit index", path: "items.12345678901234567890.name", want: "items.12345678901234567890.name"},
		{name: "empty", path: "", want: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, (validation.Field{Path: test.path}).Label())
		})
	}
}

func TestFieldPosition(t *testing.T) {
	type input struct {
		Items []string `json:"items"`
	}
	type position struct {
		path     string
		index    string
		position string
		ok       bool
	}

	in := &input{Items: []string{"a", "b", "c"}}
	var got []position
	errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Items, rule.Each(rule.Func(func(_ context.Context, field validation.Field) error {
		index, pos, ok := field.Position()
		got = append(got, position{path: field.Path, index: index, position: pos, ok: ok})
		return nil
	}))))
	require.NoError(t, err)
	assert.Empty(t, errs)
	assert.Equal(t, []position{
		{path: "items.0", index: "0", position: "1", ok: true},
		{path: "items.1", index: "1", position: "2", ok: true},
		{path: "items.2", index: "2", position: "3", ok: true},
	}, got)

	_, _, ok := (validation.Field{Path: "items"}).Position()
	assert.False(t, ok)
}

func TestFieldOther(t *testing.T) {
	type leaf struct {
		Label string `json:"label"`
	}
	type input struct {
		Name   string  `json:"name"`
		Alias  *string `json:"alias"`
		Blank  *string `json:"blank"`
		Hidden *string `json:"hidden"`
		Items  []leaf  `json:"items"`
		Any    any     `json:"any"`
	}

	alias := "alias"
	blank := "   "
	in := &input{
		Name:  "luna",
		Alias: &alias,
		Blank: &blank,
		Items: []leaf{{Label: "first"}, {Label: "second"}},
		Any:   &alias,
	}
	seen := map[string]validation.Field{}
	errs, err := validation.Validate(t.Context(), in, rule.Field(&in.Name, rule.Func(func(_ context.Context, field validation.Field) error {
		for _, path := range []string{
			"name", "alias", "blank", "hidden", "items.0.label", "items.1.label",
			"items.2.label", "items.-1", "any", "missing",
		} {
			seen[path] = field.Other(path)
		}
		return nil
	})))
	require.NoError(t, err)
	assert.Empty(t, errs)

	assert.Equal(t, "name", seen["name"].Path)
	assert.Equal(t, "luna", seen["name"].Value)
	assert.True(t, seen["name"].Present)
	assert.Equal(t, validation.KindString, seen["name"].Kind())
	assert.Equal(t, "name", seen["name"].Label())

	assert.Equal(t, in.Alias, seen["alias"].Value)
	assert.True(t, seen["alias"].Present)
	assert.Equal(t, validation.KindString, seen["alias"].Kind())
	assert.Equal(t, in.Blank, seen["blank"].Value)
	assert.False(t, seen["blank"].Present)
	assert.Equal(t, validation.KindString, seen["blank"].Kind())

	assert.Nil(t, seen["hidden"].Value)
	assert.False(t, seen["hidden"].Present)
	assert.Equal(t, validation.KindInvalid, seen["hidden"].Kind())
	assert.Equal(t, "first", seen["items.0.label"].Value)
	assert.True(t, seen["items.0.label"].Present)
	assert.Equal(t, "second", seen["items.1.label"].Value)
	assert.True(t, seen["items.1.label"].Present)
	assert.False(t, seen["items.2.label"].Present)
	assert.Equal(t, validation.KindInvalid, seen["items.2.label"].Kind())
	assert.False(t, seen["items.-1"].Present)
	assert.Equal(t, in.Any, seen["any"].Value)
	assert.True(t, seen["any"].Present)
	assert.Equal(t, validation.KindString, seen["any"].Kind())
	assert.False(t, seen["missing"].Present)
	assert.Equal(t, validation.KindInvalid, seen["missing"].Kind())

	other := (validation.Field{Path: "name"}).Other("password")
	assert.Equal(t, "password", other.Path)
	assert.Nil(t, other.Value)
	assert.False(t, other.Present)
	assert.Equal(t, validation.KindInvalid, other.Kind())
}

func TestFieldFail(t *testing.T) {
	replace := map[string]string{"value": "kept"}
	err := (validation.Field{Path: "name"}).Fail("custom", "bad :value", replace)
	var failure *validation.Failure
	require.True(t, errors.As(err, &failure))
	assert.Equal(t, "custom", failure.Rule)
	assert.Equal(t, "bad :value", failure.Message)
	assert.Equal(t, replace, failure.Replace)
}

func TestFieldFileAndSometimes(t *testing.T) {
	upload := testUpload{name: "a.png", size: 4, contentType: "image/png", extension: "png"}
	tests := []struct {
		name     string
		value    any
		wantFile bool
	}{
		{name: "upload value", value: upload, wantFile: true},
		{name: "upload pointer", value: &upload, wantFile: true},
		{name: "string", value: "not a file"},
		{name: "nil", value: nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := (validation.Field{Value: test.value}).File()
			assert.Equal(t, test.wantFile, ok)
			if !test.wantFile {
				assert.Nil(t, got)
				return
			}
			require.NotNil(t, got)
			assert.Equal(t, "a.png", got.Name())
			assert.Equal(t, int64(4), got.Size())
			assert.Equal(t, "image/png", got.ContentType())
			assert.Equal(t, "png", got.Extension())
		})
	}

	present := validation.Sometimes[string]{Value: "luna", Present: true}
	value, ok := present.Get()
	assert.True(t, ok)
	assert.Equal(t, "luna", value)
	var absent validation.Sometimes[int]
	valueInt, ok := absent.Get()
	assert.False(t, ok)
	assert.Zero(t, valueInt)
}

func TestFieldFailureCarriesRuleAndReplace(t *testing.T) {
	type input struct {
		Name string `json:"name"`
	}

	in := input{Name: "luna"}
	errs, err := validation.Validate(t.Context(), &in, rule.Field(&in.Name, &inspect{reject: true}))
	require.NoError(t, err)
	require.Len(t, errs, 1)
	assert.Equal(t, []string{"custom failure: name"}, errs.Messages("name"))
}
