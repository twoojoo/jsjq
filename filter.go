package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// inputVar is the JavaScript variable holding the current input.
const inputVar = "$"

var numberRe = regexp.MustCompile(`^(0[xXbBoO][0-9a-fA-F_]+|([0-9][0-9_]*)?(\.[0-9_]*)?([eE][+-]?[0-9_]+)?)n?`)

// operandKeywords are the reserved words after which an expression may start.
var operandKeywords = map[string]bool{
	"return": true, "typeof": true, "instanceof": true, "in": true, "of": true,
	"new": true, "delete": true, "void": true, "throw": true, "case": true,
	"do": true, "else": true, "yield": true, "await": true, "extends": true, "default": true,
}

// translateFilter turns a jq-style filter into a plain JavaScript expression.
//
// A dot found where JavaScript expects an operand refers to the input, so
// ".a", ".[0]", "{x: .a}" and ".a.map(v => v * .k)" become "$.a", "$[0]",
// "{x: $.a}" and "$.a.map(v => v * $.k)". The jq spellings `."key"` and
// `.a.[0]` are accepted too. Everything else is left untouched.
func translateFilter(src string) string {
	if strings.TrimSpace(src) == "" {
		return inputVar
	}
	var out strings.Builder
	var braces []bool // open braces; true marks a template literal's "${"
	operand := true   // whether an operand (not an operator) is expected next
	member := false   // whether the previous token was a member-access dot

	for i := 0; i < len(src); {
		rest := src[i:]
		c := rest[0]
		emit := func(n int) {
			out.WriteString(rest[:n])
			i += n
		}

		r, size := utf8.DecodeRuneInString(rest)
		if unicode.IsSpace(r) {
			emit(size)
			continue
		}
		if n := commentLen(rest); n > 0 {
			emit(n)
			continue
		}

		wasMember := member
		member = false

		switch {
		case c == '"' || c == '\'':
			n := stringLen(rest)
			if wasMember {
				out.WriteString("[" + rest[:n] + "]")
				i += n
			} else {
				emit(n)
			}
			operand = false

		case c == '`':
			n, open := templateLen(rest, 1)
			emit(n)
			if open {
				braces = append(braces, true)
			}
			operand = open

		case c == '{':
			braces = append(braces, false)
			emit(1)
			operand = true

		case c == '}':
			template := false
			if n := len(braces); n > 0 {
				template = braces[n-1]
				braces = braces[:n-1]
			}
			operand = false
			if template {
				n, open := templateLen(rest, 1)
				emit(n)
				if open {
					braces = append(braces, true)
				}
				operand = open
			} else {
				emit(1)
			}

		case isIdentStart(r):
			n := identLen(rest)
			operand = !wasMember && operandKeywords[rest[:n]]
			emit(n)

		case isDigit(c) || operand && c == '.' && len(rest) > 1 && isDigit(rest[1]):
			emit(len(numberRe.FindString(rest)))
			operand = false

		case strings.HasPrefix(rest, "..."):
			emit(3)
			operand = true

		case strings.HasPrefix(rest, "?.") && !(len(rest) > 2 && isDigit(rest[2])):
			emit(2)
			operand, member = false, true
			if strings.HasPrefix(src[i:], "[") {
				member = false
			}

		case c == '.':
			next, _ := utf8.DecodeRuneInString(rest[1:])
			quoted := next == '"' || next == '\''
			if operand {
				out.WriteString(inputVar)
			}
			if isIdentStart(next) || !operand && !quoted && next != '[' {
				out.WriteByte('.')
			}
			i++
			member = isIdentStart(next) || quoted || !operand && next != '['
			operand = false

		case c == '/' && operand:
			emit(regexLen(rest))
			operand = false

		case c == ')' || c == ']':
			emit(1)
			operand = false

		case strings.HasPrefix(rest, "++") || strings.HasPrefix(rest, "--"):
			emit(2)

		default:
			emit(size)
			operand = true
		}
	}
	return out.String()
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isIdentStart(r rune) bool {
	return r == '$' || r == '_' || r == '#' || r == '\\' || unicode.IsLetter(r)
}

func identLen(s string) int {
	for i, r := range s {
		if !isIdentStart(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) {
			return i
		}
	}
	return len(s)
}

func commentLen(s string) int {
	var end string
	switch {
	case strings.HasPrefix(s, "//"):
		end = "\n"
	case strings.HasPrefix(s, "/*"):
		end = "*/"
	default:
		return 0
	}
	if n := strings.Index(s[2:], end); n >= 0 {
		return 2 + n + len(end)
	}
	return len(s)
}

func stringLen(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case s[0]:
			return i + 1
		}
	}
	return len(s)
}

// templateLen measures a chunk of template literal text starting at from. It
// ends with the closing backtick or, when open is true, with "${".
func templateLen(s string, from int) (n int, open bool) {
	for i := from; i < len(s); i++ {
		switch {
		case s[i] == '\\':
			i++
		case s[i] == '`':
			return i + 1, false
		case strings.HasPrefix(s[i:], "${"):
			return i + 2, true
		}
	}
	return len(s), false
}

func regexLen(s string) int {
	class := false
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return i + 1
			}
		case '\n':
			return i
		}
	}
	return len(s)
}
