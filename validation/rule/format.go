package rule

import (
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/Cappucci-no/luna/validation"
)

var Email = Check{name: "email", fail: func(f validation.Field) (bool, map[string]string) {
	text, ok := f.String()
	if !ok {
		return false, nil
	}
	addr, err := mail.ParseAddress(text)
	return err == nil && addr.Address == text, nil
}}

var URL = Check{name: "url", fail: func(f validation.Field) (bool, map[string]string) {
	text, ok := f.String()
	if !ok {
		return false, nil
	}
	u, err := url.Parse(text)
	return err == nil && u.Scheme != "" && u.Host != "", nil
}}

var String = Check{name: "string", fail: func(f validation.Field) (bool, map[string]string) {
	_, ok := f.String()
	return ok, nil
}}

var Integer = Check{name: "integer", fail: func(f validation.Field) (bool, map[string]string) {
	_, ok := f.Int()
	return ok, nil
}}

var Numeric = Check{name: "numeric", fail: func(f validation.Field) (bool, map[string]string) {
	_, ok := f.Numeric()
	return ok, nil
}}

var Array = Check{name: "array", fail: func(f validation.Field) (bool, map[string]string) {
	return f.Kind() == validation.KindArray, nil
}}

func allRunes(text string, ok func(rune) bool) bool {
	for _, r := range text {
		if !ok(r) {
			return false
		}
	}
	return true
}

var Alpha = Check{name: "alpha", fail: func(f validation.Field) (bool, map[string]string) {
	text, ok := f.String()
	return ok && allRunes(text, unicode.IsLetter), nil
}}

var AlphaNum = Check{name: "alpha_num", fail: func(f validation.Field) (bool, map[string]string) {
	text, ok := f.String()
	return ok && allRunes(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }), nil
}}

var AlphaDash = Check{name: "alpha_dash", fail: func(f validation.Field) (bool, map[string]string) {
	text, ok := f.String()
	return ok && allRunes(text, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_'
	}), nil
}}

var Lowercase = Check{name: "lowercase", fail: func(f validation.Field) (bool, map[string]string) {
	text, ok := f.String()
	return ok && text == strings.ToLower(text), nil
}}

var Uppercase = Check{name: "uppercase", fail: func(f validation.Field) (bool, map[string]string) {
	text, ok := f.String()
	return ok && text == strings.ToUpper(text), nil
}}

func StartsWith(prefixes ...string) validation.Rule {
	return Check{name: "starts_with", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		for _, p := range prefixes {
			if strings.HasPrefix(text, p) {
				return true, nil
			}
		}
		return false, map[string]string{"values": strings.Join(prefixes, ", ")}
	}}
}

func EndsWith(suffixes ...string) validation.Rule {
	return Check{name: "ends_with", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		for _, s := range suffixes {
			if strings.HasSuffix(text, s) {
				return true, nil
			}
		}
		return false, map[string]string{"values": strings.Join(suffixes, ", ")}
	}}
}

func Regex(pattern string) validation.Rule {
	return Check{name: "regex", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		return compiledRegexp(pattern).MatchString(text), nil
	}}
}

func NotRegex(pattern string) validation.Rule {
	return Check{name: "not_regex", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		return !compiledRegexp(pattern).MatchString(text), nil
	}}
}

var regexCache sync.Map

func compiledRegexp(pattern string) *regexp.Regexp {
	if cached, ok := regexCache.Load(pattern); ok {
		return cached.(*regexp.Regexp)
	}
	re := regexp.MustCompile(pattern)
	regexCache.Store(pattern, re)
	return re
}
