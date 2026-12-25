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

type (
	// Rule validates one field.
	Rule interface {
		Validate(ctx context.Context, field Field) error
	}

	// File describes an uploaded file exposed to validation rules.
	File interface {
		Name() string
		Size() int64
		ContentType() string
		Extension() string
	}

	// Failure records a rule failure before its message is formatted.
	Failure struct {
		Rule    string
		Message string
		Replace map[string]string
	}

	// FieldError groups the messages recorded for one field path.
	FieldError struct {
		Field    string
		Messages []string
	}

	// Errors groups validation messages by field path.
	Errors []FieldError

	// Validator holds compiled rules for repeated input validation.
	Validator struct {
		Rules Rules
	}

	// Input holds the validation target and optional data for partial validation.
	Input struct {
		Target any
		Data   map[string]any
	}

	run struct {
		rules   Rules
		partial bool
		lookup  func(path string) (any, bool)
	}

	fieldTarget struct {
		path  string
		typ   reflect.Type
		label string
		index int
	}
)

// MaxError is the maximum number of field entries validation collects before stopping.
const MaxError = 128

// Error returns the failure message or a fallback naming the failed rule.
func (f *Failure) Error() string {
	return cmp.Or(f.Message, "the "+f.Rule+" rule failed")
}

// Messages returns the messages recorded for path, or nil if none exist.
//
//	messages := failures.Messages("email")
func (e Errors) Messages(path string) []string {
	for _, field := range e {
		if field.Field == path {
			return field.Messages
		}
	}
	return nil
}

// Any reports whether validation recorded any field errors.
//
//	hasErrors := failures.Any()
func (e Errors) Any() bool {
	return len(e) > 0
}

// Error returns a summary of the validation failures.
func (e Errors) Error() string {
	if len(e) == 0 {
		return "validation failed"
	}
	return "validation failed: " + e[0].Field
}

// Add appends a message for path, creating the field entry when needed.
//
//	failures.Add("email", "is invalid")
func (e *Errors) Add(path, message string) {
	for i := range *e {
		if (*e)[i].Field == path {
			(*e)[i].Messages = append((*e)[i].Messages, message)
			return
		}
	}
	*e = append(*e, FieldError{Field: path, Messages: []string{message}})
}

// MarshalJSON implements json.Marshaler.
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

// Validate checks in using v.Rules, or the target's Rules method when v.Rules is unset.
// A non-nil error reports invalid input or a rule execution error.
//
//	failures, err := v.Validate(ctx, validation.Input{Target: &user})
func (v Validator) Validate(ctx context.Context, in Input) (Errors, error) {
	run, err := newRun(v.Rules, in)
	if err != nil {
		return nil, err
	}
	return run.check(ctx)
}

// Validate checks target using explicit fields or its Rules method.
// It panics if target is nil.
//
//	failures, err := validation.Validate(ctx, &user, rule.Field(&user.Email, rule.Required))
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

// newRun requires Target and uses non-nil Data for partial lookups.
func newRun(rules Rules, in Input) (*run, error) {
	if in.Target == nil {
		return nil, errors.New("validation: Input.Target is required")
	}
	r := &run{rules: rules}
	if in.Data != nil {
		r.partial = true
		r.lookup = func(path string) (any, bool) { return lookupPath(in.Data, path) }
	} else {
		target, err := structValue(in.Target)
		if err != nil {
			return nil, err
		}
		r.lookup = func(path string) (any, bool) { return lookupStruct(target, path) }
	}

	if r.rules.fields == nil {
		if provider, ok := in.Target.(interface{ Rules() Rules }); ok {
			r.rules = provider.Rules()
		}
	}
	return r, nil
}

// check collects unique messages per path and stops at MaxError field entries.
func (r *run) check(ctx context.Context) (Errors, error) {
	var failed Errors
	for _, spec := range r.rules.fields {
		for _, target := range r.expand(spec.pattern) {
			field := r.field(target)
			messages, err := r.checkField(ctx, field, spec)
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

// checkField skips absent optional fields, runs implicit rules on absent fields in full input,
// and stops after failures for implicit or bailed rules.
func (r *run) checkField(ctx context.Context, field Field, spec fieldRuleSpec) ([]string, error) {
	var messages []string
	for _, rule := range spec.rules {
		implicit, isImplicit := rule.(interface{ Implicit() bool })
		implicitOn := isImplicit && implicit.Implicit()
		if implicitOn {
			if !field.Present && r.partial {
				continue
			}
		} else if !field.Present {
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
		if spec.bail || implicitOn {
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

// expandInto resolves wildcard segments, inheriting the wildcard label and indexing matched elements.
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
	if len(rest) == 0 {
		base := strings.Join(prefix, ".")
		if _, name := r.rules.typeOf(joinPath(base, "*")); name != "" {
			label = name
		}
		for i := range count {
			path := joinPath(base, strconv.Itoa(i))
			*out = append(*out, fieldTarget{path: path, typ: elemType, label: label, index: i})
		}

		return
	}

	for i := range count {
		sub := append(slices.Clip(prefix), strconv.Itoa(i))
		r.expandInto(rest, sub, label, out)
	}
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
