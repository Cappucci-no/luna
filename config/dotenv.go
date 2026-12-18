package config

import (
	"fmt"
	"os"
	"strings"
)

// readDotenv reads and parses one dotenv file without any third-party parser.
func readDotenv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	return parseDotenv(string(data))
}

func parseDotenv(data string) (map[string]string, error) {
	data = strings.TrimPrefix(strings.ReplaceAll(data, "\r\n", "\n"), "\uFEFF")
	vars := map[string]string{}
	p := &dotenvParser{source: data, vars: vars}
	if err := p.parse(); err != nil {
		return nil, err
	}

	return vars, nil
}

type dotenvParser struct {
	source string
	pos    int
	line   int
	vars   map[string]string
}

func (p *dotenvParser) parse() error {
	p.line = 1
	for {
		p.skipHorizontal()
		if p.pos >= len(p.source) {
			return nil
		}
		switch p.source[p.pos] {
		case '\n':
			p.pos++
			p.line++
			continue
		case '#':
			p.skipLine()
			continue
		}

		line := p.line
		key, err := p.key()
		if err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
		p.skipHorizontal()
		if p.pos >= len(p.source) || p.source[p.pos] != '=' {
			return fmt.Errorf("line %d: expected '=' after %q", line, key)
		}
		p.pos++
		p.skipHorizontal()

		value, err := p.value()
		if err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
		p.vars[key] = value
	}
}

func (p *dotenvParser) skipHorizontal() {
	for p.pos < len(p.source) {
		switch p.source[p.pos] {
		case ' ', '\t', '\f', '\v':
			p.pos++
		default:
			return
		}
	}
}

func (p *dotenvParser) skipLine() {
	for p.pos < len(p.source) && p.source[p.pos] != '\n' {
		p.pos++
	}
}

func (p *dotenvParser) key() (string, error) {
	if strings.HasPrefix(p.source[p.pos:], "export") {
		end := p.pos + len("export")
		if end < len(p.source) && (p.source[end] == ' ' || p.source[end] == '\t') {
			p.pos = end
			p.skipHorizontal()
		}
	}

	start := p.pos
	for p.pos < len(p.source) {
		c := p.source[p.pos]
		if c == '=' || c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			break
		}
		p.pos++
	}
	key := strings.TrimSpace(p.source[start:p.pos])
	if key == "" {
		return "", fmt.Errorf("expected a variable name")
	}
	for i, c := range key {
		valid := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if i > 0 {
			valid = valid || c == '.' || c == '-' || c >= '0' && c <= '9'
		}
		if !valid {
			return "", fmt.Errorf("invalid variable name %q", key)
		}
	}

	return key, nil
}

func (p *dotenvParser) value() (string, error) {
	if p.pos >= len(p.source) || p.source[p.pos] == '\n' {
		return "", nil
	}
	if p.source[p.pos] != '"' && p.source[p.pos] != '\'' {
		start := p.pos
		for p.pos < len(p.source) && p.source[p.pos] != '\n' {
			p.pos++
		}
		raw := strings.TrimRight(p.source[start:p.pos], " \t\r")
		if i := inlineComment(raw); i >= 0 {
			raw = strings.TrimRight(raw[:i], " \t\r")
		}

		return p.expand(raw), nil
	}

	quote := p.source[p.pos]
	p.pos++
	var value strings.Builder
	for p.pos < len(p.source) {
		c := p.source[p.pos]
		p.pos++
		if c == quote {
			p.skipHorizontal()
			if p.pos < len(p.source) && p.source[p.pos] == '#' {
				p.skipLine()
			} else if p.pos < len(p.source) && p.source[p.pos] != '\n' {
				return "", fmt.Errorf("unexpected character %q after quoted value", p.source[p.pos])
			}
			if quote == '"' {
				return strings.ReplaceAll(p.expand(value.String()), "\x00", "$"), nil
			}

			return value.String(), nil
		}
		if quote == '"' && c == '\\' {
			if p.pos >= len(p.source) {
				return "", fmt.Errorf("unterminated quoted value")
			}
			escaped := p.source[p.pos]
			p.pos++
			switch escaped {
			case 'n':
				value.WriteByte('\n')
			case 'r':
				value.WriteByte('\r')
			case 't':
				value.WriteByte('\t')
			case '\\', '"', '\'':
				value.WriteByte(escaped)
			case '$':
				value.WriteByte(0)
			case '\n':
				p.line++
			default:
				value.WriteByte('\\')
				value.WriteByte(escaped)
			}
			continue
		}
		if c == '\n' {
			p.line++
		}
		value.WriteByte(c)
	}

	return "", fmt.Errorf("unterminated quoted value")
}

// inlineComment returns the index of a '#' that starts a comment in an
// unquoted value, or -1 when there is none.
func inlineComment(value string) int {
	for i := 1; i < len(value); i++ {
		if value[i] == '#' && (value[i-1] == ' ' || value[i-1] == '\t') {
			return i
		}
	}

	return -1
}

func (p *dotenvParser) expand(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); {
		if value[i] != '$' {
			out.WriteByte(value[i])
			i++
			continue
		}
		if i+1 >= len(value) {
			out.WriteByte('$')
			break
		}
		next := value[i+1]
		if next == '{' {
			end := strings.IndexByte(value[i+2:], '}')
			if end < 0 {
				out.WriteByte('$')
				i++
				continue
			}
			body := value[i+2 : i+2+end]
			i += end + 3
			out.WriteString(p.expandBrace(body))
			continue
		}
		if isNameStart(next) {
			end := i + 2
			for end < len(value) && isNamePart(value[end]) {
				end++
			}
			out.WriteString(p.lookup(value[i+1 : end]))
			i = end
			continue
		}
		out.WriteByte('$')
		i++
	}

	return out.String()
}

func (p *dotenvParser) expandBrace(body string) string {
	name, fallback := body, ""
	hasFallback := false
	if i := strings.Index(body, ":-"); i >= 0 {
		name, fallback, hasFallback = body[:i], body[i+2:], true
	} else if i := strings.IndexByte(body, '-'); i >= 0 {
		name, fallback, hasFallback = body[:i], body[i+1:], true
	}
	value, set := p.lookupFound(name)
	if !set && hasFallback || value == "" && strings.Contains(body, ":-") {
		return p.expand(fallback)
	}

	return value
}

func (p *dotenvParser) lookup(name string) string {
	value, _ := p.lookupFound(name)

	return value
}

func (p *dotenvParser) lookupFound(name string) (string, bool) {
	if value, ok := p.vars[name]; ok {
		return value, true
	}

	return os.LookupEnv(name)
}

func isNameStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isNamePart(c byte) bool {
	return isNameStart(c) || c >= '0' && c <= '9'
}
