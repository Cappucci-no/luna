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

var (
	// Email requires the text to be a valid email address on its own.
	Email = Check{name: "email", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		addr, err := mail.ParseAddress(text)
		return err == nil && addr.Address == text, nil
	}}

	// URL requires the text to be an absolute URL with a scheme and host.
	URL = Check{name: "url", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		u, err := url.Parse(text)
		return err == nil && u.Scheme != "" && u.Host != "", nil
	}}

	// String requires the field value to be a string.
	String = Check{name: "string", fail: func(f validation.Field) (bool, map[string]string) {
		_, ok := f.String()
		return ok, nil
	}}

	// Integer requires the field value to be an integer.
	Integer = Check{name: "integer", fail: func(f validation.Field) (bool, map[string]string) {
		_, ok := f.Int()
		return ok, nil
	}}

	// Numeric requires the field value to be a number.
	Numeric = Check{name: "numeric", fail: func(f validation.Field) (bool, map[string]string) {
		_, ok := f.Numeric()
		return ok, nil
	}}

	// Array requires the field value to be a slice, array, or map.
	Array = Check{name: "array", fail: func(f validation.Field) (bool, map[string]string) {
		return f.Kind() == validation.KindArray, nil
	}}

	// Alpha requires the text to contain only Unicode letters.
	Alpha = Check{name: "alpha", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		return ok && allRunes(text, unicode.IsLetter), nil
	}}

	// AlphaNum requires the text to contain only Unicode letters and digits.
	AlphaNum = Check{name: "alpha_num", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		return ok && allRunes(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }), nil
	}}

	// AlphaDash requires the text to contain only Unicode letters, digits, dashes, and underscores.
	AlphaDash = Check{name: "alpha_dash", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		return ok && allRunes(text, func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_'
		}), nil
	}}

	// Lowercase requires the text to equal its lowercase form.
	Lowercase = Check{name: "lowercase", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		return ok && text == strings.ToLower(text), nil
	}}

	// Uppercase requires the text to equal its uppercase form.
	Uppercase = Check{name: "uppercase", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		return ok && text == strings.ToUpper(text), nil
	}}
)

// StartsWith requires the text to start with one of the given prefixes.
//
//	rule.Field(&f.Code, rule.StartsWith("LUNA-", "TEST-"))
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

// EndsWith requires the text to end with one of the given suffixes.
//
//	rule.Field(&f.Domain, rule.EndsWith(".test", ".example"))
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

// Regex requires the text to match pattern.
// An invalid pattern panics when checked against a string field.
//
//	rule.Field(&f.Code, rule.Regex(`^[a-z]{4}$`))
func Regex(pattern string) validation.Rule {
	return Check{name: "regex", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		return compiledRegexp(pattern).MatchString(text), nil
	}}
}

// NotRegex requires the text not to match pattern.
// An invalid pattern panics when checked against a string field.
//
//	rule.Field(&f.Slug, rule.NotRegex(`^\d+$`))
func NotRegex(pattern string) validation.Rule {
	return Check{name: "not_regex", fail: func(f validation.Field) (bool, map[string]string) {
		text, ok := f.String()
		if !ok {
			return false, nil
		}
		return !compiledRegexp(pattern).MatchString(text), nil
	}}
}

func allRunes(text string, ok func(rune) bool) bool {
	for _, r := range text {
		if !ok(r) {
			return false
		}
	}
	return true
}

// regexCache stores compiled patterns so repeated validation avoids recompiling them.
var regexCache sync.Map

// compiledRegexp returns the cached regular expression for pattern, compiling it on first use.
func compiledRegexp(pattern string) *regexp.Regexp {
	if cached, ok := regexCache.Load(pattern); ok {
		return cached.(*regexp.Regexp)
	}
	re := regexp.MustCompile(pattern)
	regexCache.Store(pattern, re)
	return re
}
