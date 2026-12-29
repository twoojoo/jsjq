package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"strings"

	"github.com/dop251/goja"
)

const stdinName = "<stdin>"

// parseError is malformed JSON input: unlike filter errors, it ends the run.
type parseError struct{ msg string }

func (e *parseError) Error() string { return e.msg }

// inputs reads the values a filter is applied to.
type inputs struct {
	rt     *runtime
	opts   *options
	stdin  io.Reader
	onFail func(msg string) // called when a file can't be read; reading goes on

	name string // current file, empty before the first one
	pos  *lineReader
	line int // newlines consumed so far in the current file
}

// location describes the current position for error messages.
func (in *inputs) location() string {
	if in.name == "" {
		return "<unknown>"
	}
	return fmt.Sprintf("%s:%d", in.name, in.line)
}

func (in *inputs) filename() string {
	if in.name == stdinName || in.name == argName {
		return ""
	}
	return in.name
}

func (in *inputs) all() iter.Seq2[goja.Value, error] {
	if !in.opts.slurp {
		return in.values()
	}
	return func(yield func(goja.Value, error) bool) {
		if in.opts.rawInput {
			var text strings.Builder
			for r := range in.files() {
				if _, err := io.Copy(&text, r); err != nil {
					in.readFailed(err)
				}
			}
			yield(in.rt.str(text.String()), nil)
			return
		}
		items := []any{}
		for v, err := range in.values() {
			if err != nil {
				yield(nil, err)
				return
			}
			items = append(items, v)
		}
		yield(in.rt.vm.NewArray(items...), nil)
	}
}

func (in *inputs) values() iter.Seq2[goja.Value, error] {
	read := in.readJSON
	switch {
	case in.opts.rawInput:
		read = in.readLines
	case in.opts.stream:
		read = in.readEvents
	}
	return func(yield func(goja.Value, error) bool) {
		for r := range in.files() {
			if !read(r, yield) {
				return
			}
		}
	}
}

const argName = "<argument>"

// files opens each input in turn. An operand that names no file but looks like
// JSON is used as the input itself.
func (in *inputs) files() iter.Seq[io.Reader] {
	return func(yield func(io.Reader) bool) {
		names := in.opts.files
		if len(names) == 0 {
			names = []string{"-"}
		}
		for _, name := range names {
			var r io.Reader
			var f *os.File
			if name == "-" {
				in.name, r = stdinName, in.stdin
			} else {
				var err error
				in.name = name
				if f, err = os.Open(name); err == nil {
					r = f
				} else if strings.ContainsAny(name[:min(1, len(name))], `{["`) {
					in.name, r = argName, strings.NewReader(name)
				} else {
					in.onFail(fmt.Sprintf("Could not open file %s: %s", name, reason(err)))
					continue
				}
			}
			in.line = 0
			in.pos = &lineReader{r: skipBOM(r), seq: in.opts.seq}
			ok := yield(in.pos)
			if f != nil {
				f.Close()
			}
			if !ok {
				return
			}
		}
	}
}

func (in *inputs) readFailed(err error) {
	in.onFail(fmt.Sprintf("Could not read %s: %s", in.name, reason(err)))
}

func (in *inputs) readLines(r io.Reader, yield func(goja.Value, error) bool) bool {
	br := bufio.NewReader(r)
	for {
		text, err := br.ReadString('\n')
		if text != "" {
			in.line++
			if !yield(in.rt.str(strings.TrimSuffix(text, "\n")), nil) {
				return false
			}
		}
		if err != nil {
			if err != io.EOF {
				in.readFailed(err)
			}
			return true
		}
	}
}

// fail reports a decoding error, returning whether the next file may be read.
func (in *inputs) fail(err error, offset int64, yield func(goja.Value, error) bool) bool {
	perr := in.syntaxError(err, offset)
	if perr == nil {
		in.readFailed(err)
		return true
	}
	yield(nil, perr)
	return false
}

// syntaxError converts a decoder error, or returns nil if it is an I/O error.
func (in *inputs) syntaxError(err error, offset int64) *parseError {
	var syntax *json.SyntaxError
	msg := ""
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF) || err == io.EOF:
		msg, offset = "Unfinished JSON term", in.pos.read
	case errors.As(err, &syntax):
		msg = syntax.Error()
	default:
		return nil
	}
	line, col := in.pos.locate(offset)
	in.line = line - 1
	return &parseError{fmt.Sprintf("%s at line %d, column %d", msg, line, col)}
}

func (in *inputs) readJSON(r io.Reader, yield func(goja.Value, error) bool) bool {
	dec := json.NewDecoder(r)
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == io.EOF {
			return true
		} else if err != nil {
			offset := dec.InputOffset()
			var syntax *json.SyntaxError
			if errors.As(err, &syntax) {
				offset = syntax.Offset
			}
			return in.fail(err, offset, yield)
		}
		in.line = in.pos.advance(dec.InputOffset())
		v, err := in.rt.build(raw)
		if err != nil {
			yield(nil, err)
			return false
		}
		if !yield(v, nil) {
			return false
		}
	}
}

// readEvents implements --stream: [path, leaf] and closing [path] events,
// produced while reading so that huge documents need not fit in memory.
func (in *inputs) readEvents(r io.Reader, yield func(goja.Value, error) bool) bool {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	vm := in.rt.vm
	path := []any{}
	stopped := false

	send := func(items ...any) bool {
		in.line = in.pos.advance(dec.InputOffset())
		stopped = !yield(vm.NewArray(items...), nil)
		return !stopped
	}
	pathArray := func() goja.Value { return vm.NewArray(path...) }

	var walk func(tok json.Token) error
	walk = func(tok json.Token) error {
		delim, nested := tok.(json.Delim)
		if !nested {
			leaf := goja.Null()
			switch t := tok.(type) {
			case json.Number:
				var err error
				if leaf, err = in.rt.build(json.RawMessage(t)); err != nil {
					return err
				}
			case string:
				leaf = in.rt.str(t)
			case bool:
				leaf = vm.ToValue(t)
			}
			send(pathArray(), leaf)
			return nil
		}

		depth := len(path)
		path = append(path, nil)
		count := 0
		for ; ; count++ {
			tok, err := dec.Token()
			if err != nil {
				return err
			}
			if tok == json.Delim(']') || tok == json.Delim('}') {
				break
			}
			if delim == '{' {
				path[depth] = in.rt.str(tok.(string))
				if tok, err = dec.Token(); err != nil {
					return err
				}
			} else {
				path[depth] = count
			}
			if err := walk(tok); err != nil || stopped {
				return err
			}
		}
		if count > 0 {
			send(pathArray())
			path = path[:depth]
			return nil
		}
		path = path[:depth]
		if delim == '{' {
			send(pathArray(), vm.NewObject())
		} else {
			send(pathArray(), vm.NewArray())
		}
		return nil
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return true
		}
		if err == nil {
			err = walk(tok)
		}
		if stopped {
			return false
		}
		if err != nil {
			offset := dec.InputOffset() + 1
			if in.opts.streamErrors {
				if perr := in.syntaxError(err, offset); perr != nil {
					yield(vm.NewArray(perr.msg, pathArray()), nil)
					return false
				}
			}
			return in.fail(err, offset, yield)
		}
	}
}

// readAllJSON parses every JSON value in text.
func readAllJSON(rt *runtime, text []byte) ([]any, error) {
	dec := json.NewDecoder(skipBOM(bytes.NewReader(text)))
	values := []any{}
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == io.EOF {
			return values, nil
		} else if err != nil {
			return nil, err
		}
		v, err := rt.build(raw)
		if err != nil {
			return nil, err
		}
		values = append(values, v)
	}
}

func skipBOM(r io.Reader) io.Reader {
	br := bufio.NewReader(r)
	if head, _ := br.Peek(3); string(head) == "\uFEFF" {
		br.Discard(3)
	}
	return br
}

// reason extracts the bare cause of a file error, without operation and path.
func reason(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}
	return err.Error()
}

// lineReader maps byte offsets to lines, remembering only the newlines that
// follow the last consumed value.
type lineReader struct {
	r        io.Reader
	seq      bool // blank out the RS characters of application/json-seq
	read     int64
	newlines []int64 // offsets of the newlines not consumed yet
	line     int     // newlines already consumed
	last     int64   // offset following the last consumed newline
}

func (l *lineReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	for i, c := range p[:n] {
		switch {
		case c == '\n':
			l.newlines = append(l.newlines, l.read+int64(i))
		case c == 0x1e && l.seq:
			p[i] = ' '
		}
	}
	l.read += int64(n)
	return n, err
}

// advance marks everything before offset as consumed. Like jq, it also counts
// a newline immediately following the value.
func (l *lineReader) advance(offset int64) int {
	n := 0
	for n < len(l.newlines) && l.newlines[n] <= offset {
		l.last = l.newlines[n] + 1
		n++
	}
	l.newlines = l.newlines[n:]
	l.line += n
	return l.line
}

// locate returns the 1-based line and column of the byte ending at offset.
func (l *lineReader) locate(offset int64) (line, col int) {
	line = l.advance(offset-1) + 1
	return line, int(max(0, offset-l.last))
}
