// Package validation validates bound request data against declarative rules
// before a handler uses it. It ports the design of go.laravel.com/validation
// with no third-party dependencies: a Rule sees a read-only Field view, fails
// with a *Failure, and rules build messages from :placeholders.
//
// Define a form with json tags and a Rules method that binds rules to its
// fields with For and rule.Field:
//
//	type StoreUser struct {
//		Name  string `json:"name"`
//		Email string `json:"email"`
//	}
//
//	func (f *StoreUser) Rules() validation.Rules {
//		return validation.For(f,
//			rule.Field(&f.Name, rule.Required, rule.Max(100)),
//			rule.Field(&f.Email, rule.Required, rule.Email),
//		)
//	}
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

// Rule validates a single Field. Validate returns nil when the field passes, a
// *Failure when it fails, or any other error when validation cannot complete.
// Non-Failure errors abort validation and propagate to the caller.
//
// Rules skip missing, null, or blank fields unless the rule also implements
// Implicit() bool and returns true. When an implicit rule fails, no further
// rules run on that field.
type Rule interface {
	Validate(ctx context.Context, field Field) error
}

// File represents an uploaded file inspected by file validation rules.
type File interface {
	// Name returns the original filename sent by the client.
	Name() string
	// Size returns the file size in bytes.
	Size() int64
	// ContentType returns the MIME type detected from the file contents.
	ContentType() string
	// Extension returns the extension inferred from the file contents, without
	// a leading dot.
	Extension() string
}

// Failure reports that a Field did not satisfy a Rule.
type Failure struct {
	// Rule names the failed rule, such as "max", used to pick the default message.
	Rule string
	// Message overrides the default message. It may contain placeholders.
	Message string
	// Replace supplies values for extra placeholders, such as {"max": "100"}.
	Replace map[string]string
}

// Error returns Message if set, or a fallback naming Rule.
func (f *Failure) Error() string {
	return cmp.Or(f.Message, "the "+f.Rule+" rule failed")
}

// FieldError holds the validation messages for one failed field.
type FieldError struct {
	Field    string
	Messages []string
}

// Errors lists fields that failed validation in struct declaration order. It
// marshals to JSON as an object mapping each field path to its messages.
type Errors []FieldError

// Messages returns the messages for path, or nil if that field passed.
func (e Errors) Messages(path string) []string {
	for _, field := range e {
		if field.Field == path {
			return field.Messages
		}
	}
	return nil
}

// Any reports whether any field failed.
func (e Errors) Any() bool { return len(e) > 0 }

// Error implements error so a failed validation can be returned directly.
func (e Errors) Error() string {
	if len(e) == 0 {
		return "validation failed"
	}
	return "validation failed: " + e[0].Field
}

// Add appends message to the errors for path.
func (e *Errors) Add(path, message string) {
	for i := range *e {
		if (*e)[i].Field == path {
			(*e)[i].Messages = append((*e)[i].Messages, message)
			return
		}
	}
	*e = append(*e, FieldError{Field: path, Messages: []string{message}})
}

// MarshalJSON encodes e as {field: [messages]}, preserving field order.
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

// MaxError is the number of failed fields collected before validation stops, so
// a large list of bad items cannot inflate a response.
const MaxError = 128

// Validator checks an Input against a set of Rules.
type Validator struct {
	Rules Rules
}

// Input holds the bound target struct and, optionally, the raw submitted data.
// When Data is nil, presence and values are read directly from Target's fields.
type Input struct {
	// Target is a required non-nil pointer to the struct being validated.
	Target any
	// Data optionally holds the submitted parameters bound into Target. When
	// nil, presence is read from Target's own field values.
	Data map[string]any
}

// Validate checks in against v's rules. It returns failing fields as Errors in
// struct order, or an error when a rule cannot complete.
func (v Validator) Validate(ctx context.Context, in Input) (Errors, error) {
	run, err := newRun(v.Rules, in)
	if err != nil {
		return nil, err
	}
	return run.check(ctx)
}

// Validate checks target's fields using its own Rules method, or the given
// fields when passed, without an HTTP request.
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

// expand returns the concrete leaf targets for a rule pattern. A "*" segment
// expands to each element index of the matching collection, read from submitted
// data when present or from the target struct otherwise.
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
