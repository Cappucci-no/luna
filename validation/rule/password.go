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

// Password validates a password against sensible defaults: at least 8
// characters. Chain Min, Max, Letters, MixedCase, Numbers, or Symbols to tighten
// the policy for a field:
//
//	rule.Field(&f.Password, rule.Required, rule.Password.Min(12).Numbers(), rule.Confirmed())
var Password = PasswordRule{defaults: true}

// PasswordRule is the Rule for Password. A password that misses several
// requirements reports a message for each unless Message replaces them.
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

// Min requires at least n characters and overrides the default length.
func (p PasswordRule) Min(n int) PasswordRule {
	p.defaults = false
	p.min = max(1, n)
	return p
}

// Max allows at most n characters when n is positive.
func (p PasswordRule) Max(n int) PasswordRule {
	p.defaults = false
	p.max = max(0, n)
	return p
}

// Letters requires at least one letter.
func (p PasswordRule) Letters() PasswordRule {
	p.defaults = false
	p.letters = true
	return p
}

// MixedCase requires at least one uppercase and one lowercase letter.
func (p PasswordRule) MixedCase() PasswordRule {
	p.defaults = false
	p.mixedCase = true
	return p
}

// Numbers requires at least one number.
func (p PasswordRule) Numbers() PasswordRule {
	p.defaults = false
	p.numbers = true
	return p
}

// Symbols requires at least one symbol, punctuation character, or space.
func (p PasswordRule) Symbols() PasswordRule {
	p.defaults = false
	p.symbols = true
	return p
}

// Message returns a copy that reports text when any requirement fails.
func (p PasswordRule) Message(text string) PasswordRule {
	p.message = text
	return p
}

// Validate checks f against p's requirements.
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

// Implicit reports that the password rule runs even when the field is blank so
// its length requirement is enforced by Required-style presence semantics.
func (p PasswordRule) Implicit() bool { return false }

// Bail reports that reporting continues so every missing requirement is shown.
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

func hasSymbol(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.Is(unicode.Z, r) || unicode.Is(unicode.S, r) || unicode.Is(unicode.P, r)
	})
}
