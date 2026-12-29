package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
)

const colorReset = "\x1b[0m"

// colorSet holds the escape sequences for each kind of value.
type colorSet struct {
	null, false_, true_, number, str, array, object, key string
}

var colorsRe = regexp.MustCompile(`^[0-9;]*(:[0-9;]*)*$`)

// newColorSet builds jq's default colors, overridden by a JQ_COLORS-like spec.
func newColorSet(spec string) *colorSet {
	codes := []string{"0;90", "0;39", "0;39", "0;39", "0;32", "1;39", "1;39", "1;34"}
	if spec != "" && colorsRe.MatchString(spec) {
		copy(codes, strings.Split(spec, ":"))
	}
	for i, c := range codes {
		codes[i] = "\x1b[" + c + "m"
	}
	return &colorSet{codes[0], codes[1], codes[2], codes[3], codes[4], codes[5], codes[6], codes[7]}
}

// printer lays out the compact JSON text produced by JSON.stringify.
type printer struct {
	indent string // empty for compact output
	sort   bool
	ascii  bool
	colors *colorSet // nil for monochrome output
}

func (p *printer) format(src string) string {
	var out strings.Builder
	p.value(&out, src, 0, 0)
	return out.String()
}

func (p *printer) newline(out *strings.Builder, depth int) {
	if p.indent != "" {
		out.WriteByte('\n')
		for range depth {
			out.WriteString(p.indent)
		}
	}
}

func (p *printer) paint(out *strings.Builder, color func(*colorSet) string, text string) {
	if p.colors == nil {
		out.WriteString(text)
		return
	}
	out.WriteString(color(p.colors) + text + colorReset)
}

// value writes the value starting at src[i] and returns the offset of its end.
func (p *printer) value(out *strings.Builder, src string, i, depth int) int {
	switch src[i] {
	case '[', '{':
		return p.container(out, src, i, depth)
	case '"':
		end := i + stringLen(src[i:])
		p.paint(out, func(c *colorSet) string { return c.str }, p.quote(src[i:end]))
		return end
	}
	end := i
	for end < len(src) && !strings.ContainsRune(",]}", rune(src[end])) {
		end++
	}
	p.paint(out, func(c *colorSet) string {
		switch src[i] {
		case 'n':
			return c.null
		case 'f':
			return c.false_
		case 't':
			return c.true_
		}
		return c.number
	}, src[i:end])
	return end
}

func (p *printer) container(out *strings.Builder, src string, i, depth int) int {
	object := src[i] == '{'
	start, reset := "", ""
	if p.colors != nil {
		start, reset = p.colors.array, colorReset
		if object {
			start = p.colors.object
		}
	}
	// jq resets the color after an object's punctuation, not after an array's.
	sep := ""
	if object {
		sep = reset
	}

	out.WriteString(start + src[i:i+1])
	i++
	if src[i] == ']' || src[i] == '}' {
		out.WriteString(src[i:i+1] + reset)
		return i + 1
	}

	member := func(at int) int {
		if object {
			end := at + stringLen(src[at:])
			p.paint(out, func(c *colorSet) string { return c.key }, p.quote(src[at:end]))
			out.WriteString(start + ":")
			if p.indent != "" {
				out.WriteByte(' ')
			}
			out.WriteString(reset)
			at = end + 1
		}
		return p.value(out, src, at, depth+1)
	}
	comma := func() {
		out.WriteString(start + ",")
	}

	p.newline(out, depth+1)
	out.WriteString(sep)
	if object && p.sort {
		type entry struct {
			key string
			at  int
		}
		var entries []entry
		for {
			end := i + stringLen(src[i:])
			entries = append(entries, entry{unquote(src[i:end]), i})
			i = skipValue(src, end+1)
			if src[i] == '}' {
				break
			}
			i++
		}
		slices.SortStableFunc(entries, func(a, b entry) int { return strings.Compare(a.key, b.key) })
		for n, e := range entries {
			if n > 0 {
				comma()
				p.newline(out, depth+1)
				out.WriteString(sep)
			}
			member(e.at)
		}
	} else {
		for i = member(i); src[i] == ','; i = member(i + 1) {
			comma()
			p.newline(out, depth+1)
			out.WriteString(sep)
		}
	}
	out.WriteString(start)
	p.newline(out, depth)
	out.WriteString(start + src[i:i+1] + reset)
	return i + 1
}

// skipValue returns the offset following the value that starts at src[i].
func skipValue(src string, i int) int {
	for depth := 0; i < len(src); {
		switch src[i] {
		case '"':
			i += stringLen(src[i:])
			continue
		case '[', '{':
			depth++
		case ']', '}':
			if depth == 0 {
				return i
			}
			depth--
		case ',':
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return i
}

// quote adapts an already quoted JSON string to jq's escaping rules.
func (p *printer) quote(s string) string {
	s = strings.ReplaceAll(s, "\x7f", `\u007f`)
	if !p.ascii {
		return s
	}
	var out strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80:
			out.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}
