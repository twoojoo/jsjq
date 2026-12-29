package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/dop251/goja"
)

// parse converts one JSON text to a JavaScript value.
func (rt *runtime) parse(text string) (goja.Value, error) {
	var raw json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, err
	}
	return rt.build(raw)
}

// build is JSON.parse for text that is already known to be valid, which makes
// it much faster than validating it all over again.
func (rt *runtime) build(raw json.RawMessage) (goja.Value, error) {
	b := builder{vm: rt.vm, src: strings.ToValidUTF8(string(raw), "\uFFFD")}
	return b.value()
}

type builder struct {
	vm  *goja.Runtime
	src string
	pos int
}

// peek skips white space and returns the next byte.
func (b *builder) peek() byte {
	for {
		switch c := b.src[b.pos]; c {
		case ' ', '\t', '\r', '\n':
			b.pos++
		default:
			return c
		}
	}
}

func (b *builder) value() (goja.Value, error) {
	switch b.peek() {
	case '{':
		return b.object()
	case '[':
		return b.array()
	case '"':
		return b.vm.ToValue(b.str()), nil
	case 't':
		b.pos += len("true")
		return b.vm.ToValue(true), nil
	case 'f':
		b.pos += len("false")
		return b.vm.ToValue(false), nil
	case 'n':
		b.pos += len("null")
		return goja.Null(), nil
	}
	return b.number(), nil
}

func (b *builder) number() goja.Value {
	start := b.pos
	for b.pos < len(b.src) && strings.IndexByte("+-.eE0123456789", b.src[b.pos]) >= 0 {
		b.pos++
	}
	text := b.src[start:b.pos]
	if n, err := strconv.ParseInt(text, 10, 64); err == nil && n != 0 {
		return b.vm.ToValue(n)
	}
	// Out of range numbers become infinite, as in JavaScript.
	f, _ := strconv.ParseFloat(text, 64)
	return b.vm.ToValue(f)
}

func (b *builder) str() string {
	start := b.pos
	b.pos += stringLen(b.src[start:])
	text := b.src[start:b.pos]
	if strings.IndexByte(text, '\\') < 0 {
		return text[1 : len(text)-1]
	}
	return unquote(text)
}

func (b *builder) array() (goja.Value, error) {
	b.pos++
	items := []any{}
	for b.peek() != ']' {
		v, err := b.value()
		if err != nil {
			return nil, err
		}
		items = append(items, v)
		if b.peek() == ',' {
			b.pos++
		}
	}
	b.pos++
	return b.vm.NewArray(items...), nil
}

func (b *builder) object() (goja.Value, error) {
	b.pos++
	obj := b.vm.NewObject()
	for b.peek() != '}' {
		key := b.str()
		b.peek()
		b.pos++ // colon
		v, err := b.value()
		if err != nil {
			return nil, err
		}
		if key == "__proto__" {
			// A plain assignment would change the prototype.
			err = obj.DefineDataProperty(key, v, goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_TRUE)
		} else {
			err = obj.Set(key, v)
		}
		if err != nil {
			return nil, err
		}
		if b.peek() == ',' {
			b.pos++
		}
	}
	b.pos++
	return obj, nil
}
