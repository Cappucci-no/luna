package validation

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// FieldRules describes the rules, display label, and type-mismatch message for a
// single struct field. Build it with rule.Field.
type FieldRules interface {
	FieldSpec() (ptr any, rules []Rule, label, invalid string)
}

// Rules holds the validation rules and labels for a struct. Build it with For.
type Rules struct {
	set    bool
	fields []fieldRuleSpec
	labels map[string]string
	types  map[string]reflect.Type
}

type fieldRuleSpec struct {
	pattern string
	rules   []Rule
}

// For builds a Rules set for target, a non-nil pointer to a struct, resolving
// each FieldRules against target's fields by their json tags.
func For[S any](target *S, fields ...FieldRules) Rules {
	return forTarget(target, fields...)
}

func forTarget(target any, fields ...FieldRules) Rules {
	rv := reflect.ValueOf(target)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		panic(fmt.Sprintf("validation: For requires a non-nil pointer to a struct, not %T", target))
	}
	elem := rv.Elem()
	if elem.Kind() != reflect.Struct {
		panic(fmt.Sprintf("validation: For requires a pointer to a struct, not %T", target))
	}

	index := indexFields(elem)
	rs := Rules{set: true, fields: make([]fieldRuleSpec, 0, len(fields)), types: map[string]reflect.Type{}}
	resolve := func(ptr any) string { return index.lookup(ptr).path }
	for _, entry := range fields {
		if entry == nil {
			continue
		}
		ptr, list, label, _ := entry.FieldSpec()
		info := index.lookup(ptr)
		rs.describe(info.path, label)
		addFieldRules(&rs, resolve, info.path, info.typ, list)
	}
	return rs
}

func addFieldRules(rs *Rules, resolve func(any) string, path string, fieldType reflect.Type, list []Rule) {
	rs.types[path] = fieldType
	var dest *[]Rule
	for _, r := range list {
		if r == nil {
			continue
		}
		if group, ok := r.(ruleGroup); ok {
			addFieldRules(rs, resolve, path, fieldType, group.UnwrapRules())
			dest = nil
			continue
		}
		if each, ok := r.(eachRule); ok {
			elemType := elementType(fieldType, path)
			itemPath := path + ".*"
			itemRules, label := each.EachSpec()
			rs.describe(itemPath, label)
			addFieldRules(rs, resolve, itemPath, elemType, itemRules)
			dest = nil
			continue
		}
		if resolver, ok := r.(fieldResolver); ok {
			r = resolver.ResolveField(resolve)
		}
		if dest == nil {
			dest = rs.fieldRulesPtr(path, len(list))
		}
		*dest = append(*dest, r)
	}
}

func (rs *Rules) fieldRulesPtr(pattern string, capHint int) *[]Rule {
	for i := range rs.fields {
		if rs.fields[i].pattern == pattern {
			return &rs.fields[i].rules
		}
	}
	rs.fields = append(rs.fields, fieldRuleSpec{pattern: pattern, rules: make([]Rule, 0, capHint)})
	return &rs.fields[len(rs.fields)-1].rules
}

func (rs *Rules) describe(path, label string) {
	if label == "" {
		return
	}
	if rs.labels == nil {
		rs.labels = map[string]string{}
	}
	rs.labels[path] = label
}

// typeOf returns the Go field type and label recorded for a pattern.
func (rs *Rules) typeOf(pattern string) (reflect.Type, string) {
	return rs.types[pattern], rs.labels[pattern]
}

type ruleGroup interface {
	UnwrapRules() []Rule
}

// fieldResolver resolves a sibling field pointer to its path during For, so
// rules such as Same, Different, and After can compare two fields.
type fieldResolver interface {
	ResolveField(resolve func(ptr any) string) Rule
}

type eachRule interface {
	EachSpec() (rules []Rule, label string)
}

func elementType(t reflect.Type, path string) reflect.Type {
	if t == nil {
		return nil
	}
	u := t
	for u.Kind() == reflect.Pointer {
		u = u.Elem()
	}
	switch u.Kind() {
	case reflect.Slice, reflect.Array:
		return u.Elem()
	case reflect.Map:
		if u.Key().Kind() == reflect.String {
			return u.Elem()
		}
	}
	panic(fmt.Sprintf("validation: rule.Each on %s requires a slice, array, or map field, not %s", path, t))
}

// rulesOf calls target's Rules method when it has one.
func rulesOf(target any) (Rules, error) {
	if provider, ok := target.(interface{ Rules() Rules }); ok {
		return provider.Rules(), nil
	}
	return Rules{}, nil
}

// fieldIndex maps a field pointer's absolute address, within one struct
// instance, to its JSON path and type. It is built per For call because the
// addresses belong to that instance.
type fieldIndex struct {
	root   reflect.Type
	info   map[uintptr]fieldInfo
	ptrErr []pointerRange
}

type fieldInfo struct {
	path string
	typ  reflect.Type
}

type pointerRange struct {
	start, end uintptr
	field      string
}

func indexFields(elem reflect.Value) *fieldIndex {
	idx := &fieldIndex{root: elem.Type(), info: map[uintptr]fieldInfo{}}
	idx.walk(elem, "")
	return idx
}

func (idx *fieldIndex) walk(elem reflect.Value, prefix string) {
	t := elem.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := jsonNameOf(f)
		if name == "" {
			continue
		}
		field := elem.Field(i)
		path := joinPath(prefix, name)
		idx.info[field.UnsafeAddr()] = fieldInfo{path: path, typ: f.Type}
		if f.Type.Kind() == reflect.Pointer && f.Type.Elem().Kind() == reflect.Struct && !field.IsNil() {
			sub := field.Elem()
			idx.ptrErr = append(idx.ptrErr, pointerRange{start: sub.UnsafeAddr(), end: sub.UnsafeAddr() + sub.Type().Size(), field: path})
			continue
		}
		if isPlainStruct(f.Type) {
			idx.walk(field, path)
		}
	}
}

func (idx *fieldIndex) lookup(ptr any) fieldInfo {
	if ptr == nil {
		panic(fmt.Sprintf("validation: field reference on %s cannot be nil", idx.root))
	}
	rv := reflect.ValueOf(ptr)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		panic(fmt.Sprintf("validation: field reference on %s must be a non-nil pointer, not %T", idx.root, ptr))
	}
	addr := rv.Pointer()
	if info, ok := idx.info[addr]; ok {
		return info
	}
	for _, pr := range idx.ptrErr {
		if addr >= pr.start && addr < pr.end {
			panic(fmt.Sprintf("validation: cannot reference a field through pointer field %s.%s; guard with rule.When", idx.root, pr.field))
		}
	}
	panic(fmt.Sprintf("validation: field pointer of type %T does not point to an exported, json-tagged field of %s", ptr, idx.root))
}

func jsonNameOf(f reflect.StructField) string {
	tag := f.Tag.Get("json")
	if tag == "" {
		return f.Name
	}
	name := strings.Split(tag, ",")[0]
	switch name {
	case "-":
		return ""
	case "":
		return f.Name
	default:
		return name
	}
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func isPlainStruct(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct && !implementsScalar(t)
}

var (
	textUnmarshaler = reflect.TypeOf((*interface{ UnmarshalText([]byte) error })(nil)).Elem()
	jsonMarshaler   = reflect.TypeOf((*interface{ MarshalJSON() ([]byte, error) })(nil)).Elem()
)

func implementsScalar(t reflect.Type) bool {
	if t.Implements(textUnmarshaler) || reflect.PointerTo(t).Implements(textUnmarshaler) {
		return true
	}
	return t.Implements(jsonMarshaler) || reflect.PointerTo(t).Implements(jsonMarshaler)
}

func structValue(target any) (reflect.Value, error) {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("validation: target must be a non-nil pointer to a struct, not %T", target)
	}
	return rv.Elem(), nil
}

func lookupStruct(value reflect.Value, path string) (any, bool) {
	cur := value
	for _, segment := range strings.Split(path, ".") {
		for cur.Kind() == reflect.Pointer || cur.Kind() == reflect.Interface {
			if cur.IsNil() {
				return nil, false
			}
			cur = cur.Elem()
		}
		switch cur.Kind() {
		case reflect.Struct:
			idx := fieldByName(cur.Type(), segment)
			if idx < 0 {
				return nil, false
			}
			cur = cur.Field(idx)
		case reflect.Slice, reflect.Array:
			i, err := strconv.Atoi(segment)
			if err != nil || i < 0 || i >= cur.Len() {
				return nil, false
			}
			cur = cur.Index(i)
		default:
			return nil, false
		}
	}
	// Unwrap interfaces so the value is concrete, but keep a non-nil pointer so
	// pointer-receiver methods (such as *Upload implementing validation.File)
	// survive. A nil pointer reports absence.
	for cur.Kind() == reflect.Interface {
		if cur.IsNil() {
			return nil, false
		}
		cur = cur.Elem()
	}
	if cur.Kind() == reflect.Pointer {
		if cur.IsNil() {
			return nil, false
		}
		return cur.Interface(), true
	}
	return cur.Interface(), true
}

func fieldByName(t reflect.Type, name string) int {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.IsExported() && jsonNameOf(f) == name {
			return i
		}
	}
	return -1
}

func lookupPath(data map[string]any, path string) (any, bool) {
	var cur any = data
	for _, segment := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			value, ok := node[segment]
			if !ok {
				return nil, false
			}
			cur = value
		case []any:
			i, err := strconv.Atoi(segment)
			if err != nil || i < 0 || i >= len(node) {
				return nil, false
			}
			cur = node[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

func collectionLen(value any) (int, bool) {
	if value == nil {
		return 0, false
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Len(), true
	}
	return 0, false
}

// elementTypeOf returns the element type of a collection value.
func elementTypeOf(value any) reflect.Type {
	if value == nil {
		return nil
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return rv.Type().Elem()
	}
	return nil
}

func marshalJSON(value any) ([]byte, error) { return json.Marshal(value) }
