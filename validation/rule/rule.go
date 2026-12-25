package rule

import (
	"context"
	"errors"
	"slices"

	"github.com/Cappucci-no/luna/validation"
)

type (
	// Check describes a rule evaluated by one of its predicate callbacks.
	Check struct {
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

	// FieldRules binds rules to a struct field pointer.
	FieldRules struct {
		ptr   any
		rules []validation.Rule
		label string
	}

	// EachRule applies rules to each element of a collection field.
	EachRule struct {
		rules []validation.Rule
		label string
	}

	// whenGroup holds rules that are active only when its condition was true.
	whenGroup struct {
		rules []validation.Rule
	}

	// customMessage overrides the failure message of a wrapped rule.
	customMessage struct {
		inner validation.Rule
		text  string
	}

	// Func adapts a function to a validation.Rule.
	//
	//	rule.Func(func(_ context.Context, f validation.Field) error { ... })
	Func func(ctx context.Context, field validation.Field) error

	// bail marks where validation stops after the first failure.
	bail struct{}

	// Number is the set of integer and floating-point types accepted by size rules.
	Number interface {
		~int | ~int8 | ~int16 | ~int32 | ~int64 |
			~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
			~float32 | ~float64
	}
)

// Bail stops the remaining rules on a field or each item after its first failure.
//
//	rule.Field(&f.Tags, rule.Each(rule.Bail, rule.Required, rule.Max(10)))
var Bail validation.Rule = bail{}

// Message returns a copy of the Check that reports text on failure.
//
//	rule.Field(&f.Name, rule.Required.Message("Add a :attribute."))
func (c Check) Message(text string) Check {
	c.message = text
	return c
}

// Validate runs the check and returns a *validation.Failure when it fails.
// It panics if a field reference is used outside validation.For.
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

// Implicit reports whether the check runs even when the field is absent.
func (c Check) Implicit() bool { return c.implicit }

// ResolveField binds the referenced field pointer to its resolved path.
func (c Check) ResolveField(resolve func(ptr any) string) validation.Rule {
	if c.otherPtr == nil {
		return c
	}
	c.otherPath = resolve(c.otherPtr)
	c.otherPtr = nil
	return c
}

// Field binds rules to the field pointed to by ptr.
//
//	rule.Field(&f.Email, rule.Required, rule.Email)
func Field[T any](ptr *T, rules ...validation.Rule) FieldRules {
	return FieldRules{ptr: ptr, rules: rules}
}

// Label returns a copy of the FieldRules with the given attribute label.
//
//	rule.Field(&f.Title, rule.Required).Label("headline")
func (f FieldRules) Label(label string) FieldRules {
	f.label = label
	return f
}

// FieldSpec returns the bound pointer, rules, and label for validation.For.
func (f FieldRules) FieldSpec() (ptr any, rules []validation.Rule, label, invalid string) {
	return f.ptr, f.rules, f.label, ""
}

// Each applies rules to every element of a slice, array, or string-keyed map field.
// It panics if the returned rule is validated directly.
//
//	rule.Field(&f.Tags, rule.Each(rule.Required))
func Each(rules ...validation.Rule) EachRule { return EachRule{rules: rules} }

// Label returns a copy of the EachRule with the given label for its items.
//
//	rule.Each(rule.Required).Label("tag")
func (e EachRule) Label(label string) EachRule {
	e.label = label
	return e
}

// EachSpec returns the item rules and label for validation.For.
func (e EachRule) EachSpec() (rules []validation.Rule, label string) {
	return e.rules, e.label
}

// Validate panics because Each must be expanded by validation.For.
func (EachRule) Validate(context.Context, validation.Field) error {
	panic("validation: rule.Each must be used inside validation.For")
}

// When returns rules that run only when cond is true.
// It panics if the returned rule is validated directly.
//
//	rule.Field(&f.Company, rule.When(f.Type == "business", rule.Required))
func When(cond bool, rules ...validation.Rule) validation.Rule {
	if !cond {
		return whenGroup{}
	}
	return whenGroup{rules: slices.Clone(rules)}
}

// UnwrapRules returns the rules to run for the active condition.
func (w whenGroup) UnwrapRules() []validation.Rule { return w.rules }

// Validate panics because When must be expanded directly inside validation.For.
func (whenGroup) Validate(context.Context, validation.Field) error {
	panic("validation: rule.When must be used directly inside validation.For")
}

// Message returns a rule that uses text for every failure of r.
//
//	rule.Field(&f.Status, rule.Message(rule.Max(2), "status must stay within :max"))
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

// wrapMessages applies Message to each non-nil rule, dropping nil entries.
func wrapMessages(rules []validation.Rule, text string) []validation.Rule {
	wrapped := make([]validation.Rule, 0, len(rules))
	for _, item := range rules {
		if item != nil {
			wrapped = append(wrapped, Message(item, text))
		}
	}
	return wrapped
}

// Validate runs the wrapped rule and replaces its failure message with text.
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

// Implicit reports whether the wrapped rule runs on absent fields.
func (m customMessage) Implicit() bool {
	if imp, ok := m.inner.(interface{ Implicit() bool }); ok {
		return imp.Implicit()
	}
	return false
}

// Bail reports whether the wrapped rule marks a bail point.
func (m customMessage) Bail() bool {
	if bail, ok := m.inner.(interface{ Bail() bool }); ok {
		return bail.Bail()
	}
	return false
}

// ResolveField resolves the wrapped rule's field reference, if any.
func (m customMessage) ResolveField(resolve func(any) string) validation.Rule {
	if res, ok := m.inner.(interface {
		ResolveField(func(any) string) validation.Rule
	}); ok {
		m.inner = res.ResolveField(resolve)
	}
	return m
}

// Validate calls fn with ctx and field.
func (fn Func) Validate(ctx context.Context, field validation.Field) error {
	return fn(ctx, field)
}

// Validate always passes because bail only marks where validation stops.
func (bail) Validate(context.Context, validation.Field) error { return nil }

// Bail reports true so validation stops after the first failure.
func (bail) Bail() bool { return true }
