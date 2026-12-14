// Package rule provides the built-in validation rules used in a form's Rules
// method with validation.For and Field:
//
//	func (f *StoreUser) Rules() validation.Rules {
//		return validation.For(f,
//			rule.Field(&f.Name, rule.Required, rule.Max(100)),
//			rule.Field(&f.Email, rule.Required, rule.Email),
//		)
//	}
//
// Rules other than implicit presence rules such as Required skip fields that are
// missing, null, or blank. Size rules such as Min and Max measure each field by
// its Go type: characters for strings, value for numbers, item count for
// collections. Use When for conditional rules, Each for slice elements, Func
// for one-off checks, and Bail to stop on a field's first failure.
package rule

import (
	"context"
	"errors"
	"slices"

	"github.com/Cappucci-no/luna/validation"
)

// Check is a built-in validation.Rule whose message can be customized with
// Message.
type Check struct {
	name       string
	implicit   bool
	message    string
	fail       func(f validation.Field) (bool, map[string]string)
	failCtx    func(ctx context.Context, f validation.Field) (bool, map[string]string)
	passes     func(f validation.Field) bool
	passesCtx  func(ctx context.Context, f validation.Field) bool
	replace    map[string]string
	otherPtr   any
	otherPath  string
	passesRef  func(f validation.Field, other string) bool
	replaceRef func(f validation.Field, other string) map[string]string
}

// Message returns a copy of c that reports text instead of the default message.
func (c Check) Message(text string) Check {
	c.message = text
	return c
}

// Validate checks f against c and returns a *validation.Failure when it fails.
func (c Check) Validate(ctx context.Context, f validation.Field) error {
	var ok bool
	var replace map[string]string
	switch {
	case c.passesRef != nil:
		if c.otherPath == "" && c.otherPtr != nil {
			panic("validation: rule." + c.name + " must be used inside validation.For")
		}
		ok = c.passesRef(f, c.otherPath)
		if !ok && c.replaceRef != nil {
			replace = c.replaceRef(f, c.otherPath)
		}
	case c.passesCtx != nil:
		ok, replace = c.passesCtx(ctx, f), c.replace
	case c.passes != nil:
		ok, replace = c.passes(f), c.replace
	case c.failCtx != nil:
		ok, replace = c.failCtx(ctx, f)
	default:
		ok, replace = c.fail(f)
	}
	if ok {
		return nil
	}
	return &validation.Failure{Rule: c.name, Message: c.message, Replace: replace}
}

// Implicit reports whether c runs even when a field is missing, null, or blank.
func (c Check) Implicit() bool { return c.implicit }

// ResolveField resolves a sibling field pointer against the enclosing struct.
func (c Check) ResolveField(resolve func(ptr any) string) validation.Rule {
	if c.otherPtr == nil {
		return c
	}
	c.otherPath = resolve(c.otherPtr)
	c.otherPtr = nil
	return c
}

// FieldRules holds the rules and label for one struct field.
type FieldRules struct {
	ptr   any
	rules []validation.Rule
	label string
}

// Field attaches rules to the struct field pointed to by ptr inside For:
//
//	rule.Field(&f.Title, rule.Required, rule.Max(255))
func Field[T any](ptr *T, rules ...validation.Rule) FieldRules {
	return FieldRules{ptr: ptr, rules: rules}
}

// Label sets the display name used for :attribute in messages.
func (f FieldRules) Label(label string) FieldRules {
	f.label = label
	return f
}

// FieldSpec implements validation.FieldRules.
func (f FieldRules) FieldSpec() (ptr any, rules []validation.Rule, label, invalid string) {
	return f.ptr, f.rules, f.label, ""
}

// EachRule validates every element of a slice, array, or map field.
type EachRule struct {
	rules []validation.Rule
	label string
}

// Each applies rules to each element of a slice, array, or map field.
func Each(rules ...validation.Rule) EachRule { return EachRule{rules: rules} }

// Label sets the display name used for each item; it may use :index and
// :position.
func (e EachRule) Label(label string) EachRule {
	e.label = label
	return e
}

// EachSpec returns the item rules and label for validation.For.
func (e EachRule) EachSpec() (rules []validation.Rule, label string) {
	return e.rules, e.label
}

// Validate panics: Each is expanded by validation.For, not run directly.
func (EachRule) Validate(context.Context, validation.Field) error {
	panic("validation: rule.Each must be used inside validation.For")
}

// When applies rules only when cond is true.
func When(cond bool, rules ...validation.Rule) validation.Rule {
	if !cond {
		return whenGroup{}
	}
	return whenGroup{rules: slices.Clone(rules)}
}

type whenGroup struct {
	rules []validation.Rule
}

func (whenGroup) Validate(context.Context, validation.Field) error {
	panic("validation: rule.When must be used directly inside validation.For")
}

// UnwrapRules exposes the conditional rules to validation.For.
func (w whenGroup) UnwrapRules() []validation.Rule { return w.rules }

// Message wraps any Rule so its failure reports text instead of its message.
func Message(r validation.Rule, text string) validation.Rule {
	if r == nil {
		return nil
	}
	if each, ok := r.(EachRule); ok {
		each.rules = wrapMessages(each.rules, text)
		return each
	}
	if group, ok := r.(interface{ UnwrapRules() []validation.Rule }); ok {
		return whenGroup{rules: wrapMessages(group.UnwrapRules(), text)}
	}
	return customMessage{inner: r, text: text}
}

func wrapMessages(rules []validation.Rule, text string) []validation.Rule {
	wrapped := make([]validation.Rule, 0, len(rules))
	for _, item := range rules {
		if item != nil {
			wrapped = append(wrapped, Message(item, text))
		}
	}
	return wrapped
}

type customMessage struct {
	inner validation.Rule
	text  string
}

func (m customMessage) Validate(ctx context.Context, f validation.Field) error {
	err := m.inner.Validate(ctx, f)
	if err == nil {
		return nil
	}
	var failure *validation.Failure
	if errors.As(err, &failure) {
		copied := *failure
		copied.Message = m.text
		return &copied
	}
	return err
}

func (m customMessage) Implicit() bool {
	if imp, ok := m.inner.(interface{ Implicit() bool }); ok {
		return imp.Implicit()
	}
	return false
}

func (m customMessage) Bail() bool {
	if bail, ok := m.inner.(interface{ Bail() bool }); ok {
		return bail.Bail()
	}
	return false
}

func (m customMessage) ResolveField(resolve func(any) string) validation.Rule {
	if res, ok := m.inner.(interface {
		ResolveField(func(any) string) validation.Rule
	}); ok {
		m.inner = res.ResolveField(resolve)
	}
	return m
}

// Func adapts a function to a Rule for one-off checks.
type Func func(ctx context.Context, field validation.Field) error

// Validate calls fn with ctx and field.
func (fn Func) Validate(ctx context.Context, field validation.Field) error {
	return fn(ctx, field)
}

// Bail stops remaining rules on a field after its first failure.
var Bail validation.Rule = bail{}

type bail struct{}

func (bail) Validate(context.Context, validation.Field) error { return nil }
func (bail) Bail() bool                                       { return true }

// Number constrains the numeric arguments accepted by size rules.
type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}
