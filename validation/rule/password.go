package rule

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Cappucci-no/luna/validation"
)

// PasswordRule checks a password's rune length and character requirements.
type PasswordRule struct {
	defaults  bool
	min       int
	max       int
	letters   bool
	mixedCase bool
	numbers   bool
	symbols   bool
	message   string
}

// Password requires at least 8 characters with no character requirements by default.
var Password = PasswordRule{defaults: true}

// Min returns a copy of the rule requiring at least n characters, treating values below 1 as 1.
//
//	rule.Password.Min(12)
func (p PasswordRule) Min(n int) PasswordRule {
	p.defaults = false
	p.min = max(1, n)
	return p
}

// Max returns a copy of the rule allowing at most n characters; 0 removes the maximum.
//
//	rule.Password.Max(64)
func (p PasswordRule) Max(n int) PasswordRule {
	p.defaults = false
	p.max = max(0, n)
	return p
}

// Letters returns a copy of the rule requiring at least one Unicode letter.
func (p PasswordRule) Letters() PasswordRule {
	p.defaults = false
	p.letters = true
	return p
}

// MixedCase returns a copy of the rule requiring at least one lowercase and one uppercase letter.
//
//	rule.Password.Min(12).MixedCase().Numbers()
func (p PasswordRule) MixedCase() PasswordRule {
	p.defaults = false
	p.mixedCase = true
	return p
}

// Numbers returns a copy of the rule requiring at least one Unicode number.
func (p PasswordRule) Numbers() PasswordRule {
	p.defaults = false
	p.numbers = true
	return p
}

// Symbols returns a copy of the rule requiring at least one Unicode separator, symbol, or punctuation character.
func (p PasswordRule) Symbols() PasswordRule {
	p.defaults = false
	p.symbols = true
	return p
}

// Message returns a copy of the rule using text as its failure message.
//
//	rule.Password.Message("Use a stronger :attribute.")
func (p PasswordRule) Message(text string) PasswordRule {
	p.message = text
	return p
}

// Validate checks the password's rune length and enabled character requirements.
func (p PasswordRule) Validate(_ context.Context, f validation.Field) error {
	text, ok := f.String()
	if !ok {
		return &validation.Failure{Rule: "string", Message: p.message}
	}

	minLen := p.min
	if p.defaults || minLen <= 0 {
		minLen = 8
	}

	length := utf8.RuneCountInString(text)
	var failures []error
	if length < minLen {
		failures = append(failures, &validation.Failure{
			Rule:    "min.string",
			Replace: map[string]string{"min": strconv.Itoa(minLen)},
		})
	}
	if p.max > 0 && length > p.max {
		failures = append(failures, &validation.Failure{
			Rule:    "max.string",
			Replace: map[string]string{"max": strconv.Itoa(p.max)},
		})
	}
	if p.mixedCase && !hasMixedCase(text) {
		failures = append(failures, &validation.Failure{Rule: "password.mixed"})
	}
	if p.letters && !strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.L, r) }) {
		failures = append(failures, &validation.Failure{Rule: "password.letters"})
	}
	if p.symbols && !hasSymbol(text) {
		failures = append(failures, &validation.Failure{Rule: "password.symbols"})
	}
	if p.numbers && !strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.N, r) }) {
		failures = append(failures, &validation.Failure{Rule: "password.numbers"})
	}

	if len(failures) == 0 {
		return nil
	}
	if p.message != "" {
		return &validation.Failure{Rule: "password", Message: p.message}
	}
	return errors.Join(failures...)
}

// Implicit reports false so the rule is skipped when the field is absent.
func (p PasswordRule) Implicit() bool { return false }

// Bail reports false so later rules still run after a password failure.
func (p PasswordRule) Bail() bool { return false }

func hasMixedCase(s string) bool {
	var lower, upper bool
	for _, r := range s {
		if unicode.Is(unicode.Ll, r) {
			lower = true
		} else if unicode.Is(unicode.Lu, r) {
			upper = true
		}
		if lower && upper {
			return true
		}
	}
	return false
}

// hasSymbol treats Unicode separators, symbols, and punctuation as symbols.
func hasSymbol(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.Is(unicode.Z, r) || unicode.Is(unicode.S, r) || unicode.Is(unicode.P, r)
	})
}
