package validation

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

type (
	// FieldRules declares one field's rules and optional display metadata.
	FieldRules interface {
		FieldSpec() (ptr any, rules []Rule, label, invalid string)
	}

	// Rules holds compiled field rules for repeated validation.
	Rules struct {
		fields []fieldRuleSpec
		labels map[string]string
		types  map[string]reflect.Type
	}

	fieldRuleSpec struct {
		pattern string
		rules   []Rule
		bail    bool
	}

	ruleGroup interface {
		UnwrapRules() []Rule
	}

	fieldResolver interface {
		ResolveField(resolve func(ptr any) string) Rule
	}

	eachRule interface {
		EachSpec() (rules []Rule, label string)
	}

	fieldIndex struct {
		root   reflect.Type
		info   map[uintptr]fieldInfo
		ptrErr []pointerRange
	}

	fieldInfo struct {
		path string
		typ  reflect.Type
	}

	pointerRange struct {
		start, end uintptr
		field      string
	}
)

// For compiles field declarations, including bail markers, for repeated validation.
// An explicit empty set overrides the target's Rules method.
// It panics if target is nil or not a pointer to a struct.
//
//	rules := validation.For(input, rule.Field(&input.Name, rule.Required))
func For[S any](target *S, fields ...FieldRules) Rules {
	if target == nil {
		panic(fmt.Sprintf("validation: For requires a non-nil pointer to a struct, not %T", target))
	}
	elem := reflect.ValueOf(target).Elem()
	if elem.Kind() != reflect.Struct {
		panic(fmt.Sprintf("validation: For requires a pointer to a struct, not %T", target))
	}

	idx := indexFields(elem)
	rs := Rules{
		fields: make([]fieldRuleSpec, 0, len(fields)),
		types:  make(map[string]reflect.Type, len(fields)),
	}
	resolve := func(ptr any) string { return idx.lookup(ptr).path }
	for _, entry := range fields {
		if entry == nil {
			continue
		}
		ptr, list, label, _ := entry.FieldSpec()
		info := idx.lookup(ptr)
		rs.describe(info.path, label)
		addFieldRules(&rs, resolve, info.path, info.typ, list)
	}
	return rs
}

// addFieldRules flattens grouped and each-item rules while recording bail regardless of marker order.
func addFieldRules(rs *Rules, resolve func(any) string, path string, fieldType reflect.Type, list []Rule) {
	rs.types[path] = fieldType
	var dest *fieldRuleSpec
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
			dest = rs.fieldSpec(path, len(list))
		}
		if marker, ok := r.(interface{ Bail() bool }); ok && marker.Bail() {
			dest.bail = true
			continue
		}

		dest.rules = append(dest.rules, r)
	}
}

func (rs *Rules) fieldSpec(pattern string, capHint int) *fieldRuleSpec {
	for i := range rs.fields {
		if rs.fields[i].pattern == pattern {
			return &rs.fields[i]
		}
	}
	rs.fields = append(rs.fields, fieldRuleSpec{pattern: pattern, rules: make([]Rule, 0, capHint)})
	return &rs.fields[len(rs.fields)-1]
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

func (rs *Rules) typeOf(pattern string) (reflect.Type, string) {
	return rs.types[pattern], rs.labels[pattern]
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

func indexFields(elem reflect.Value) *fieldIndex {
	idx := &fieldIndex{root: elem.Type(), info: map[uintptr]fieldInfo{}}
	idx.walk(elem, "")
	return idx
}

// walk indexes exported JSON fields and records non-nil pointer structs to reject references through them.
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

// implementsScalar prevents scalar-encoded structs from being traversed as nested fields.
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
	for segment := range strings.SplitSeq(path, ".") {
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

	for cur.Kind() == reflect.Interface {
		if cur.IsNil() {
			return nil, false
		}
		cur = cur.Elem()
	}
	if cur.Kind() == reflect.Pointer && cur.IsNil() {
		return nil, false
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
	for segment := range strings.SplitSeq(path, ".") {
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
