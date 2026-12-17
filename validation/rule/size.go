package rule

import "github.com/Cappucci-no/luna/validation"

func Min[T Number](n T) validation.Rule {
	return sizeRule("min", "min", float64(n))
}

func Max[T Number](n T) validation.Rule {
	return sizeRule("max", "max", float64(n))
}

func Size[T Number](n T) validation.Rule {
	return sizeRule("size", "size", float64(n))
}

func Between[T Number](lo, hi T) validation.Rule {
	return Check{name: "between", fail: func(f validation.Field) (bool, map[string]string) {
		got, ok := measure(f)
		if !ok {
			return false, nil
		}
		return got >= float64(lo) && got <= float64(hi),
			map[string]string{"min": formatNumber(lo), "max": formatNumber(hi)}
	}}
}

func Digits[T Number](n T) validation.Rule {
	return Check{name: "digits", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			if v, ok := f.Int(); ok {
				text, ok = formatNumber(v), true
			}
		}
		if !ok {
			return false, replaceBound("digits", n)
		}
		return len(text) == int(float64(n)), replaceBound("digits", n)
	}}
}

func sizeRule(name, placeholder string, n float64) Check {
	return Check{name: name, fail: func(f validation.Field) (bool, map[string]string) {
		got, ok := measure(f)
		if !ok {
			return false, nil
		}
		switch name {
		case "min":
			return got >= n, replaceBound(placeholder, n)
		case "max":
			return got <= n, replaceBound(placeholder, n)
		default:
			return got == n, replaceBound(placeholder, n)
		}
	}}
}

func measure(f validation.Field) (float64, bool) {
	switch f.Kind() {
	case validation.KindArray, validation.KindString:
		if n, ok := f.Len(); ok {
			return float64(n), true
		}
	}
	if n, ok := f.Numeric(); ok {
		return n, true
	}
	return 0, false
}
