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

var Password = PasswordRule{defaults: true}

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

func (p PasswordRule) Min(n int) PasswordRule {
	p.defaults = false
	p.min = max(1, n)
	return p
}

func (p PasswordRule) Max(n int) PasswordRule {
	p.defaults = false
	p.max = max(0, n)
	return p
}

func (p PasswordRule) Letters() PasswordRule {
	p.defaults = false
	p.letters = true
	return p
}

func (p PasswordRule) MixedCase() PasswordRule {
	p.defaults = false
	p.mixedCase = true
	return p
}

func (p PasswordRule) Numbers() PasswordRule {
	p.defaults = false
	p.numbers = true
	return p
}

func (p PasswordRule) Symbols() PasswordRule {
	p.defaults = false
	p.symbols = true
	return p
}

func (p PasswordRule) Message(text string) PasswordRule {
	p.message = text
	return p
}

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

func (p PasswordRule) Implicit() bool { return false }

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
