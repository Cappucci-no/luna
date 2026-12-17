package validation

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type Rule interface {
	Validate(ctx context.Context, field Field) error
}

type File interface {
	Name() string

	Size() int64

	ContentType() string

	Extension() string
}

type Failure struct {
	Rule string

	Message string

	Replace map[string]string
}

func (f *Failure) Error() string {
	return cmp.Or(f.Message, "the "+f.Rule+" rule failed")
}

type FieldError struct {
	Field    string
	Messages []string
}

type Errors []FieldError

func (e Errors) Messages(path string) []string {
	for _, field := range e {
		if field.Field == path {
			return field.Messages
		}
	}
	return nil
}

func (e Errors) Any() bool { return len(e) > 0 }

func (e Errors) Error() string {
	if len(e) == 0 {
		return "validation failed"
	}
	return "validation failed: " + e[0].Field
}

func (e *Errors) Add(path, message string) {
	for i := range *e {
		if (*e)[i].Field == path {
			(*e)[i].Messages = append((*e)[i].Messages, message)
			return
		}
	}
	*e = append(*e, FieldError{Field: path, Messages: []string{message}})
}

func (e Errors) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, field := range e {
		if i > 0 {
			b.WriteByte(',')
		}
		key, err := json.Marshal(field.Field)
		if err != nil {
			return nil, err
		}
		b.Write(key)
		b.WriteByte(':')
		value, err := json.Marshal(field.Messages)
		if err != nil {
			return nil, err
		}
		b.Write(value)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

const MaxError = 128

type Validator struct {
	Rules Rules
}

type Input struct {
	Target any

	Data map[string]any
}

func (v Validator) Validate(ctx context.Context, in Input) (Errors, error) {
	run, err := newRun(v.Rules, in)
	if err != nil {
		return nil, err
	}
	return run.check(ctx)
}

func Validate[S any](ctx context.Context, target *S, fields ...FieldRules) (Errors, error) {
	if target == nil {
		panic(fmt.Sprintf("validation: Validate requires a non-nil pointer, not nil %T", target))
	}
	var v Validator
	if len(fields) > 0 {
		v.Rules = For(target, fields...)
	}
	return v.Validate(ctx, Input{Target: target})
}

type run struct {
	rules  Rules
	data   map[string]any
	usesIn bool
	lookup func(path string) (any, bool)
}

func newRun(rules Rules, in Input) (*run, error) {
	if in.Target == nil {
		return nil, errors.New("validation: Input.Target is required")
	}
	r := &run{rules: rules}
	if in.Data != nil {
		r.data, r.usesIn = in.Data, true
		r.lookup = func(path string) (any, bool) { return lookupPath(in.Data, path) }
	} else {
		target, err := structValue(in.Target)
		if err != nil {
			return nil, err
		}
		r.lookup = func(path string) (any, bool) { return lookupStruct(target, path) }
	}
	if !r.rules.set {
		if provider, ok := in.Target.(interface{ Rules() Rules }); ok {
			r.rules = provider.Rules()
		}
	}
	return r, nil
}

func (r *run) check(ctx context.Context) (Errors, error) {
	var failed Errors
	for _, spec := range r.rules.fields {
		for _, target := range r.expand(spec.pattern) {
			field := r.field(target)
			messages, err := r.checkField(ctx, field, spec.rules)
			if err != nil {
				return nil, err
			}
			for _, message := range messages {
				if !slices.Contains(failed.Messages(field.Path), message) {
					failed.Add(field.Path, message)
				}
			}
			if len(failed) >= MaxError {
				return failed, nil
			}
		}
	}
	return failed, nil
}

func (r *run) checkField(ctx context.Context, field Field, rules []Rule) ([]string, error) {
	bail := slices.ContainsFunc(rules, func(rule Rule) bool {
		b, ok := rule.(interface{ Bail() bool })
		return ok && b.Bail()
	})
	var messages []string
	for _, rule := range rules {
		if b, ok := rule.(interface{ Bail() bool }); ok && b.Bail() {
			continue
		}
		implicit, isImplicit := rule.(interface{ Implicit() bool })
		implicitOn := isImplicit && implicit.Implicit()
		if implicitOn {
			if !field.Present && r.usesIn {
				continue
			}
		} else if isBlank(field.Value) {
			continue
		}
		err := rule.Validate(ctx, field)
		if err == nil {
			continue
		}
		failures, ok := extractFailures(err)
		if !ok {
			return nil, fmt.Errorf("validation: %s: %w", field.Path, err)
		}
		for _, failure := range failures {
			messages = append(messages, r.message(field, failure))
		}
		if bail || implicitOn {
			break
		}
	}
	return messages, nil
}

func (r *run) field(target fieldTarget) Field {
	value, present := r.lookup(target.path)
	field := Field{
		Path:    target.path,
		Value:   value,
		Present: present && !isBlank(value),
		typ:     target.typ,
		kind:    kindOfType(target.typ),
		label:   target.label,
		resolve: r.lookup,
	}
	if target.index >= 0 {
		field.index, field.hasPos = target.index, true
	}
	return field
}

func (r *run) expand(pattern string) []fieldTarget {
	typ, label := r.rules.typeOf(pattern)
	if !strings.Contains(pattern, "*") {
		return []fieldTarget{{path: pattern, typ: typ, label: label, index: -1}}
	}
	var result []fieldTarget
	r.expandInto(strings.Split(pattern, "."), nil, label, &result)
	return result
}

func (r *run) expandInto(segments, prefix []string, label string, out *[]fieldTarget) {
	if len(segments) == 0 {
		path := strings.Join(prefix, ".")
		typ, lbl := r.rules.typeOf(path)
		if lbl == "" {
			lbl = label
		}
		*out = append(*out, fieldTarget{path: path, typ: typ, label: lbl, index: -1})
		return
	}
	head, rest := segments[0], segments[1:]
	if head != "*" {
		r.expandInto(rest, append(slices.Clip(prefix), head), label, out)
		return
	}
	value, ok := r.lookup(strings.Join(prefix, "."))
	if !ok {
		return
	}
	elemType := elementTypeOf(value)
	if elemType == nil {
		return
	}
	count, ok := collectionLen(value)
	if !ok {
		return
	}
	for i := 0; i < count; i++ {
		sub := append(slices.Clip(prefix), strconv.Itoa(i))
		if len(rest) == 0 {
			lbl := label
			if _, l := r.rules.typeOf(strings.Join(append(slices.Clip(prefix), "*"), ".")); l != "" {
				lbl = l
			}
			*out = append(*out, fieldTarget{path: strings.Join(sub, "."), typ: elemType, label: lbl, index: i})
			continue
		}
		r.expandInto(rest, sub, label, out)
	}
}

type fieldTarget struct {
	path  string
	typ   reflect.Type
	label string
	index int
}

func extractFailures(err error) ([]*Failure, bool) {
	var multi interface{ Unwrap() []error }
	if errors.As(err, &multi) {
		errs := multi.Unwrap()
		out := make([]*Failure, 0, len(errs))
		for _, item := range errs {
			var failure *Failure
			if !errors.As(item, &failure) {
				return nil, false
			}
			out = append(out, failure)
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	}
	var failure *Failure
	if !errors.As(err, &failure) {
		return nil, false
	}
	return []*Failure{failure}, true
}
