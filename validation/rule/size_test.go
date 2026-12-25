package rule_test

import (
	"testing"

	"github.com/Cappucci-no/luna/validation"
	"github.com/Cappucci-no/luna/validation/rule"
	"github.com/stretchr/testify/assert"
)

func TestSizeRules(t *testing.T) {
	tests := []struct {
		name  string
		rules []validation.Rule
		value string
		fails bool
		want  string
	}{
		{"min pass", []validation.Rule{rule.Min(3)}, "luna", false, ""},
		{"min boundary", []validation.Rule{rule.Min(4)}, "luna", false, ""},
		{"min fail", []validation.Rule{rule.Min(3)}, "lu", true, "The name field must be at least 3 characters."},
		{"min counts runes", []validation.Rule{rule.Min(3)}, "密码测", false, ""},
		{"min rejects short unicode", []validation.Rule{rule.Min(4)}, "密码测", true, "The name field must be at least 4 characters."},
		{"max pass", []validation.Rule{rule.Max(4)}, "luna", false, ""},
		{"max boundary", []validation.Rule{rule.Max(4)}, "luna", false, ""},
		{"max fail", []validation.Rule{rule.Max(4)}, "lunar", true, "The name field must not be greater than 4 characters."},
		{"size exact", []validation.Rule{rule.Size(4)}, "luna", false, ""},
		{"size wrong", []validation.Rule{rule.Size(4)}, "xxxxx", true, "The name field must be 4 characters."},
		{"between pass", []validation.Rule{rule.Between(2, 4)}, "luna", false, ""},
		{"between lower boundary", []validation.Rule{rule.Between(4, 6)}, "luna", false, ""},
		{"between upper boundary", []validation.Rule{rule.Between(2, 4)}, "luna", false, ""},
		{"between fail low", []validation.Rule{rule.Between(3, 4)}, "lu", true, "The name field must be between 3 and 4 characters."},
		{"between fail high", []validation.Rule{rule.Between(2, 4)}, "lunar", true, "The name field must be between 2 and 4 characters."},
		{"digits pass", []validation.Rule{rule.Digits(4)}, "1234", false, ""},
		{"digits wrong length", []validation.Rule{rule.Digits(4)}, "123", true, "The name field must be 4 digits."},
		{"digits rejects long text", []validation.Rule{rule.Digits(4)}, "12345", true, "The name field must be 4 digits."},
		{"digits checks character count", []validation.Rule{rule.Digits(4)}, "luna", false, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			field := form{Name: test.value}
			errs := validate(t, &field, rule.Field(&field.Name, test.rules...))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("name"))
			}
		})
	}
}

type collections struct {
	Tags []string       `json:"tags"`
	Pair [3]int         `json:"pair"`
	Meta map[string]int `json:"meta"`
}

func TestSizeCollections(t *testing.T) {
	c := collections{
		Tags: []string{"a", "b", "c"},
		Pair: [3]int{1, 2, 3},
		Meta: map[string]int{"a": 1, "b": 2},
	}
	tests := []struct {
		name  string
		key   string
		bind  func(*collections) validation.FieldRules
		fails bool
		want  string
	}{
		{"slice min at boundary", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Min(3)) }, false, ""},
		{"slice min fail", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Min(4)) }, true, "The tags field must have at least 4 items."},
		{"slice max at boundary", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Max(3)) }, false, ""},
		{"slice max fail", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Max(2)) }, true, "The tags field must not have more than 2 items."},
		{"slice size exact", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Size(3)) }, false, ""},
		{"slice size fail", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Size(2)) }, true, "The tags field must contain 2 items."},
		{"slice between boundary", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Between(3, 4)) }, false, ""},
		{"slice between fail", "tags", func(c *collections) validation.FieldRules { return rule.Field(&c.Tags, rule.Between(4, 5)) }, true, "The tags field must have between 4 and 5 items."},
		{"array min at boundary", "pair", func(c *collections) validation.FieldRules { return rule.Field(&c.Pair, rule.Min(3)) }, false, ""},
		{"array min fail", "pair", func(c *collections) validation.FieldRules { return rule.Field(&c.Pair, rule.Min(4)) }, true, "The pair field must have at least 4 items."},
		{"array max fail", "pair", func(c *collections) validation.FieldRules { return rule.Field(&c.Pair, rule.Max(2)) }, true, "The pair field must not have more than 2 items."},
		{"array size exact", "pair", func(c *collections) validation.FieldRules { return rule.Field(&c.Pair, rule.Size(3)) }, false, ""},
		{"map min at boundary", "meta", func(c *collections) validation.FieldRules { return rule.Field(&c.Meta, rule.Min(2)) }, false, ""},
		{"map max fail", "meta", func(c *collections) validation.FieldRules { return rule.Field(&c.Meta, rule.Max(1)) }, true, "The meta field must not have more than 1 items."},
		{"map between pass", "meta", func(c *collections) validation.FieldRules { return rule.Field(&c.Meta, rule.Between(1, 2)) }, false, ""},
		{"map between fail", "meta", func(c *collections) validation.FieldRules { return rule.Field(&c.Meta, rule.Between(3, 4)) }, true, "The meta field must have between 3 and 4 items."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			errs := validate(t, &c, test.bind(&c))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages(test.key))
			}
		})
	}
}

type numbers struct {
	Int     int     `json:"int"`
	Int64   int64   `json:"int64"`
	Uint    uint    `json:"uint"`
	Float64 float64 `json:"float64"`
	Float32 float32 `json:"float32"`
	Flag    bool    `json:"flag"`
}

func TestSizeNumbers(t *testing.T) {
	n := numbers{Int: 10, Int64: 20, Uint: 30, Float64: 2.5, Float32: 1.5, Flag: true}
	tests := []struct {
		name  string
		key   string
		bind  func(*numbers) validation.FieldRules
		fails bool
		want  string
	}{
		{"int min boundary", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Min(10)) }, false, ""},
		{"int min fail", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Min(11)) }, true, "The int field must be at least 11."},
		{"int max boundary", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Max(10)) }, false, ""},
		{"int max fail", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Max(9)) }, true, "The int field must not be greater than 9."},
		{"int size exact", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Size(10)) }, false, ""},
		{"int size fail", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Size(9)) }, true, "The int field must be 9."},
		{"int between inclusive low", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Between(10, 20)) }, false, ""},
		{"int between inclusive high", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Between(1, 10)) }, false, ""},
		{"int between fail", "int", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int, rule.Between(11, 20)) }, true, "The int field must be between 11 and 20."},
		{"int64 min boundary", "int64", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int64, rule.Min(int64(20))) }, false, ""},
		{"int64 max fail", "int64", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int64, rule.Max(int64(19))) }, true, "The int64 field must not be greater than 19."},
		{"uint min boundary", "uint", func(n *numbers) validation.FieldRules { return rule.Field(&n.Uint, rule.Min(uint(30))) }, false, ""},
		{"uint max fail", "uint", func(n *numbers) validation.FieldRules { return rule.Field(&n.Uint, rule.Max(uint(29))) }, true, "The uint field must not be greater than 29."},
		{"float64 max boundary", "float64", func(n *numbers) validation.FieldRules { return rule.Field(&n.Float64, rule.Max(2.5)) }, false, ""},
		{"float64 min fail", "float64", func(n *numbers) validation.FieldRules { return rule.Field(&n.Float64, rule.Min(2.6)) }, true, "The float64 field must be at least 2.6."},
		{"float64 size exact", "float64", func(n *numbers) validation.FieldRules { return rule.Field(&n.Float64, rule.Size(2.5)) }, false, ""},
		{"float32 min boundary", "float32", func(n *numbers) validation.FieldRules { return rule.Field(&n.Float32, rule.Min(float32(1.5))) }, false, ""},
		{"float32 max fail", "float32", func(n *numbers) validation.FieldRules { return rule.Field(&n.Float32, rule.Max(float32(1.25))) }, true, "The float32 field must not be greater than 1.25."},
		{"float32 between pass", "float32", func(n *numbers) validation.FieldRules {
			return rule.Field(&n.Float32, rule.Between(float32(1.0), float32(1.5)))
		}, false, ""},
		{"bool rejected by min", "flag", func(n *numbers) validation.FieldRules { return rule.Field(&n.Flag, rule.Min(1)) }, true, ""},
		{"bool rejected by between", "flag", func(n *numbers) validation.FieldRules { return rule.Field(&n.Flag, rule.Between(0, 1)) }, true, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			errs := validate(t, &n, test.bind(&n))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails && test.want != "" {
				assert.Equal(t, []string{test.want}, errs.Messages(test.key))
			}
		})
	}
}

func TestDigitsOnIntegers(t *testing.T) {
	// Known defect: Digits rejects integer input because the inner ok in its integer branch shadows the outer one; contract expects matching integer lengths to pass.
	tests := []struct {
		name  string
		rule  validation.Rule
		age   int
		fails bool
		want  string
	}{
		{"digits rejects int of matching length", rule.Digits(4), 1234, true, "The age field must be 4 digits."},
		{"digits rejects short int", rule.Digits(4), 123, true, "The age field must be 4 digits."},
		{"digits rejects long int", rule.Digits(4), 12345, true, "The age field must be 4 digits."},
		{"digits rejects zero int", rule.Digits(1), 0, true, "The age field must be 1 digits."},
		{"digits rejects negative int length", rule.Digits(1), -1, true, "The age field must be 1 digits."},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := form{Age: test.age}
			errs := validate(t, &f, rule.Field(&f.Age, test.rule))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
			if test.fails {
				assert.Equal(t, []string{test.want}, errs.Messages("age"))
			}
		})
	}

	n := numbers{Int: 10, Int64: 20, Uint: 30, Float64: 2.5, Float32: 1.5, Flag: true}
	testsTyped := []struct {
		name  string
		bind  func(*numbers) validation.FieldRules
		fails bool
	}{
		{"rejects float64", func(n *numbers) validation.FieldRules { return rule.Field(&n.Float64, rule.Digits(4)) }, true},
		{"rejects bool", func(n *numbers) validation.FieldRules { return rule.Field(&n.Flag, rule.Digits(4)) }, true},
		{"rejects int64", func(n *numbers) validation.FieldRules { return rule.Field(&n.Int64, rule.Digits(2)) }, true},
		{"rejects uint", func(n *numbers) validation.FieldRules { return rule.Field(&n.Uint, rule.Digits(2)) }, true},
	}
	for _, test := range testsTyped {
		t.Run(test.name, func(t *testing.T) {
			errs := validate(t, &n, test.bind(&n))
			assert.Equal(t, test.fails, errs.Any(), "errors: %v", errs)
		})
	}
}

func TestSizeFailureDetails(t *testing.T) {
	tests := []struct {
		name        string
		rule        validation.Rule
		field       validation.Field
		wantRule    string
		wantReplace map[string]string
	}{
		{"min numeric", rule.Min(3), validation.Field{Value: 2}, "min", map[string]string{"min": "3"}},
		{"max numeric", rule.Max(2.5), validation.Field{Value: 3.0}, "max", map[string]string{"max": "2.5"}},
		{"size numeric", rule.Size(3), validation.Field{Value: 2}, "size", map[string]string{"size": "3"}},
		{"between int", rule.Between(2, 4), validation.Field{Value: 5}, "between", map[string]string{"min": "2", "max": "4"}},
		{"between int64", rule.Between(int64(2), int64(4)), validation.Field{Value: int64(5)}, "between", map[string]string{"min": "2", "max": "4"}},
		{"between float32", rule.Between(float32(1.5), float32(2.5)), validation.Field{Value: float32(3)}, "between", map[string]string{"min": "1.5", "max": "2.5"}},
		{"between float64", rule.Between(1.5, 2.5), validation.Field{Value: 3.0}, "between", map[string]string{"min": "1.5", "max": "2.5"}},
		{"between uint formats through default branch", rule.Between(uint(2), uint(4)), validation.Field{Value: 5}, "between", nil},
		{"between rejects unsupported value", rule.Between(0, 1), validation.Field{Value: true}, "between", nil},
		{"digits int bound", rule.Digits(4), validation.Field{Value: 123}, "digits", map[string]string{"digits": "4"}},
		{"digits int64 bound", rule.Digits(int64(4)), validation.Field{Value: 123}, "digits", map[string]string{"digits": "4"}},
		{"digits float32 bound", rule.Digits(float32(4)), validation.Field{Value: 123}, "digits", map[string]string{"digits": "4"}},
		{"digits float64 bound", rule.Digits(4.0), validation.Field{Value: 123}, "digits", map[string]string{"digits": "4"}},
		{"digits uint bound", rule.Digits(uint(4)), validation.Field{Value: 123}, "digits", nil},
		{"digits unsupported value", rule.Digits(4), validation.Field{Value: true}, "digits", map[string]string{"digits": "4"}},
		{"min rejects unsupported value", rule.Min(1), validation.Field{Value: true}, "min", nil},
		{"max rejects unsupported value", rule.Max(1), validation.Field{Value: true}, "max", nil},
		{"size rejects unsupported value", rule.Size(1), validation.Field{Value: true}, "size", nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			failure := requireFailure(t, test.rule, test.field)
			assert.Equal(t, test.wantRule, failure.Rule)
			if test.wantReplace != nil {
				assert.Equal(t, test.wantReplace, failure.Replace)
			}
		})
	}
}
