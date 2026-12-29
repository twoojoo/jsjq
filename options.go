package main

import (
	"fmt"
	"strconv"
	"strings"
)

// namedArg is a --arg, --argjson, --slurpfile or --rawfile triple.
type namedArg struct{ kind, name, value string }

type positionalArg struct {
	value  string
	isJSON bool
}

type options struct {
	filter    string
	hasFilter bool
	files     []string
	named     []namedArg
	posArgs   []positionalArg

	nullInput, rawInput, slurp        bool
	stream, streamErrors, seq         bool
	raw, raw0, join, ascii, sortKeys  bool
	color, monochrome, unbuffered     bool
	fromFile, exitStatus              bool
	typeOnly, interactive             bool
	help, version, buildConfiguration bool
	indent                            string
}

type flag struct {
	short byte // 0 if there is none
	long  string
	arg   string // names of the parameters, for the help text
	help  string
	set   func(*options)
}

// flags lists every option, in help order. Those taking parameters or changing
// how operands are read have no setter: parseArgs handles them.
var flags = []flag{
	{'n', "null-input", "", "use `null` as the single input value", func(o *options) { o.nullInput = true }},
	{'R', "raw-input", "", "read each line as string instead of JSON", func(o *options) { o.rawInput = true }},
	{'s', "slurp", "", "read all inputs into an array and use it as\nthe single input value", func(o *options) { o.slurp = true }},
	{'c', "compact-output", "", "compact instead of pretty-printed output", func(o *options) { o.indent = "" }},
	{'r', "raw-output", "", "output strings without escapes and quotes", func(o *options) { o.raw = true }},
	{0, "raw-output0", "", "implies -r and output NUL after each output", func(o *options) { o.raw, o.raw0 = true, true }},
	{'j', "join-output", "", "implies -r and output without newline after\neach output", func(o *options) { o.raw, o.join = true, true }},
	{'a', "ascii-output", "", "output strings by only ASCII characters\nusing escape sequences", func(o *options) { o.ascii = true }},
	{'S', "sort-keys", "", "sort keys of each object on output", func(o *options) { o.sortKeys = true }},
	{'C', "color-output", "", "colorize JSON output", func(o *options) { o.color = true }},
	{'M', "monochrome-output", "", "disable colored output", func(o *options) { o.monochrome = true }},
	{0, "tab", "", "use tabs for indentation", func(o *options) { o.indent = "\t" }},
	{0, "indent", "n", "use n spaces for indentation (max 7 spaces)", nil},
	{0, "unbuffered", "", "flush output stream after each output", func(o *options) { o.unbuffered = true }},
	{0, "stream", "", "parse the input value in streaming fashion", func(o *options) { o.stream = true }},
	{0, "stream-errors", "", "implies --stream and report parse error as\nan array", func(o *options) { o.stream, o.streamErrors = true, true }},
	{0, "seq", "", "parse input/output as application/json-seq", func(o *options) { o.seq = true }},
	{'f', "from-file", "file", "load filter from the file", func(o *options) { o.fromFile = true }},
	{0, "arg", "name value", "set $name to the string value", nil},
	{0, "argjson", "name value", "set $name to the JSON value", nil},
	{0, "slurpfile", "name file", "set $name to an array of JSON values read\nfrom the file", nil},
	{0, "rawfile", "name file", "set $name to string contents of file", nil},
	{0, "args", "", "consume remaining arguments as positional\nstring values", nil},
	{0, "jsonargs", "", "consume remaining arguments as positional\nJSON values", nil},
	{'e', "exit-status", "", "set exit status code based on the output", func(o *options) { o.exitStatus = true }},
	{'t', "type", "", "output the type of each result instead of\nits value (jsjq only)", func(o *options) { o.typeOnly = true }},
	{'i', "interactive", "", "explore each result interactively (jsjq only)", func(o *options) { o.interactive = true }},
	{'V', "version", "", "show the version", func(o *options) { o.version = true }},
	{'v', "", "", "", func(o *options) { o.version = true }}, // pre-Go alias of -V
	{0, "build-configuration", "", "show jsjq's build configuration", func(o *options) { o.buildConfiguration = true }},
	{'h', "help", "", "show the help", func(o *options) { o.help = true }},
}

// parseArgs follows jq's conventions: options and operands may be mixed, short
// options may be combined, and "--" ends the options.
func parseArgs(args []string) (*options, error) {
	o := &options{indent: "  "}
	const (
		asFiles = iota
		asStrings
		asJSON
	)
	mode, done := asFiles, false

	for i := 0; i < len(args); i++ {
		text := args[i]
		if done || text == "-" || !strings.HasPrefix(text, "-") {
			switch {
			case !o.hasFilter:
				o.filter, o.hasFilter = text, true
			case mode == asFiles:
				o.files = append(o.files, text)
			default:
				o.posArgs = append(o.posArgs, positionalArg{text, mode == asJSON})
			}
			continue
		}
		if text == "--" {
			done = true
			continue
		}

		name, long := strings.CutPrefix(text, "--")
		if !long {
			for _, c := range []byte(text[1:]) {
				f := findFlag(func(f *flag) bool { return f.short == c })
				if f == nil {
					return nil, fmt.Errorf("Unknown option %s", text)
				}
				f.set(o)
			}
			continue
		}

		f := findFlag(func(f *flag) bool { return f.long == name })
		if f == nil {
			return nil, fmt.Errorf("Unknown option %s", text)
		}
		if f.set != nil {
			f.set(o)
			continue
		}
		switch name {
		case "args":
			mode = asStrings
		case "jsonargs":
			mode = asJSON
		case "indent":
			if i+1 >= len(args) {
				return nil, fmt.Errorf("--indent takes one parameter")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < -1 || n > 7 {
				return nil, fmt.Errorf("--indent takes a number between -1 and 7")
			}
			if n == -1 {
				o.indent = "\t"
			} else {
				o.indent = strings.Repeat(" ", n)
			}
		default:
			if i+2 >= len(args) {
				return nil, fmt.Errorf("%s takes two parameters (e.g. %s %s)", text, text, f.arg)
			}
			o.named = append(o.named, namedArg{name, args[i+1], args[i+2]})
			i += 2
		}
	}
	return o, nil
}

func findFlag(match func(*flag) bool) *flag {
	for i := range flags {
		if match(&flags[i]) {
			return &flags[i]
		}
	}
	return nil
}

const usageText = `Usage:	jsjq [options] <filter> [file...]
	jsjq [options] --args <filter> [strings...]
	jsjq [options] --jsonargs <filter> [JSON_TEXTS...]
`

func helpText() string {
	var b strings.Builder
	fmt.Fprintf(&b, "jsjq - jq with JavaScript syntax [version %s]\n\n%s", versionString(), usageText)
	b.WriteString(`
jsjq applies the given filter, a JavaScript expression, to its JSON text
inputs and produces the filter's results as JSON on standard output.

In a filter, a leading dot refers to the input: '.' is the input itself,
'.foo' and '.[0]' are its members. The input is also available as '$'.

Example:

	$ echo '{"data": [1, 2, 3]}' | jsjq -c '.data.map(x => x * 2)'
	[2,4,6]

Command options:
`)
	line := func(name, help string) {
		for i, h := range strings.Split(help, "\n") {
			if i > 0 {
				name = ""
			}
			fmt.Fprintf(&b, "  %-25s %s\n", name, h)
		}
	}
	for _, f := range flags {
		if f.help == "" {
			continue
		}
		name := "    "
		if f.short != 0 {
			name = "-" + string(f.short) + ", "
		}
		line(strings.TrimRight(name+"--"+f.long+" "+f.arg, " "), f.help+";")
	}
	line("--", "terminates argument processing;")
	b.WriteString(`
Named arguments are also available as $ARGS.named, while positional
arguments are available as $ARGS.positional.
`)
	return b.String()
}
