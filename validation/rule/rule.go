package rule

import (
	"context"
	"errors"
	"slices"

	"github.com/Cappucci-no/luna/validation"
)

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

func (c Check) Message(text string) Check {
	c.message = text
	return c
}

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

func (c Check) Implicit() bool { return c.implicit }

func (c Check) ResolveField(resolve func(ptr any) string) validation.Rule {
	if c.otherPtr == nil {
		return c
	}
	c.otherPath = resolve(c.otherPtr)
	c.otherPtr = nil
	return c
}

type FieldRules struct {
	ptr   any
	rules []validation.Rule
	label string
}

func Field[T any](ptr *T, rules ...validation.Rule) FieldRules {
	return FieldRules{ptr: ptr, rules: rules}
}

func (f FieldRules) Label(label string) FieldRules {
	f.label = label
	return f
}

func (f FieldRules) FieldSpec() (ptr any, rules []validation.Rule, label, invalid string) {
	return f.ptr, f.rules, f.label, ""
}

type EachRule struct {
	rules []validation.Rule
	label string
}

func Each(rules ...validation.Rule) EachRule { return EachRule{rules: rules} }

func (e EachRule) Label(label string) EachRule {
	e.label = label
	return e
}

func (e EachRule) EachSpec() (rules []validation.Rule, label string) {
	return e.rules, e.label
}

func (EachRule) Validate(context.Context, validation.Field) error {
	panic("validation: rule.Each must be used inside validation.For")
}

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

func (w whenGroup) UnwrapRules() []validation.Rule { return w.rules }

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

type Func func(ctx context.Context, field validation.Field) error

func (fn Func) Validate(ctx context.Context, field validation.Field) error {
	return fn(ctx, field)
}

var Bail validation.Rule = bail{}

type bail struct{}

func (bail) Validate(context.Context, validation.Field) error { return nil }
func (bail) Bail() bool                                       { return true }

type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}
