// Command jsjq is a jq-like command line JSON processor whose filters are
// JavaScript expressions.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	goruntime "runtime"
	"runtime/debug"
	"strings"

	"github.com/dop251/goja"
	"golang.org/x/term"
)

// Exit codes, the same as jq's.
const (
	exitOK       = 0
	exitFalsy    = 1 // -e: the last output was false or null
	exitUsage    = 2 // usage problem or system error
	exitCompile  = 3
	exitNoOutput = 4 // -e: there was no output
	exitError    = 5
)

// version is set at release time with -ldflags "-X main.version=...".
var version string

func versionString() string {
	v := version
	if info, ok := debug.ReadBuildInfo(); ok && v == "" {
		v = info.Main.Version
	}
	if v == "" {
		v = "(devel)"
	}
	return strings.TrimPrefix(v, "v")
}

func main() {
	// Short-lived garbage dominates: trade some memory for speed.
	debug.SetGCPercent(400)
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

type app struct {
	opts   *options
	rt     *runtime
	in     *inputs
	out    *bufio.Writer
	stderr io.Writer
	print  printer
	flush  bool // after every output
	last   string
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	usageError := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "jsjq: "+format+"\nUse jsjq --help for help with command-line options.\n", a...)
		return exitUsage
	}

	opts, err := parseArgs(args)
	if err != nil {
		return usageError("%v", err)
	}
	switch {
	case opts.help:
		fmt.Fprint(stdout, helpText())
		return exitOK
	case opts.version:
		fmt.Fprintln(stdout, "jsjq-"+versionString())
		return exitOK
	case opts.buildConfiguration:
		fmt.Fprintf(stdout, "%s %s/%s\n", goruntime.Version(), goruntime.GOOS, goruntime.GOARCH)
		return exitOK
	case !opts.hasFilter:
		// Like jq, default to "." when used in a pipeline.
		if opts.fromFile || isTerminal(stdin) && isTerminal(stdout) {
			fmt.Fprint(stderr, usageText)
			return exitUsage
		}
		opts.filter = "."
	case opts.fromFile:
		text, err := os.ReadFile(opts.filter)
		if err != nil {
			fmt.Fprintf(stderr, "jsjq: error: Could not open %s: %s\n", opts.filter, reason(err))
			return exitUsage
		}
		opts.filter = string(text)
		if strings.HasPrefix(opts.filter, "#!") {
			opts.filter = "//" + opts.filter
		}
	}
	if opts.interactive && !isTerminal(stderr) {
		return usageError("--interactive needs a terminal")
	}

	a := &app{
		opts:   opts,
		out:    bufio.NewWriter(stdout),
		stderr: stderr,
		flush:  opts.unbuffered || isTerminal(stdout),
		print:  printer{indent: opts.indent, sort: opts.sortKeys, ascii: opts.ascii},
	}
	if !opts.monochrome && (opts.color || isTerminal(stdout) && os.Getenv("NO_COLOR") == "") {
		a.print.colors = newColorSet(os.Getenv("JQ_COLORS"))
	}
	defer func() {
		if err := a.out.Flush(); err != nil {
			fmt.Fprintf(stderr, "jsjq: error: writing output failed: %s\n", reason(err))
			code = exitUsage
		}
	}()

	readFailed := false
	a.in = &inputs{opts: opts, stdin: stdin, onFail: func(msg string) {
		a.message("jsjq: error: " + msg)
		readFailed = true
	}}
	var next func() (goja.Value, error, bool)
	a.rt, err = newRuntime(host{
		next: func() (goja.Value, error) {
			v, err, _ := next()
			return v, err
		},
		filename: a.in.filename,
		debug:    a.message,
	})
	if err != nil {
		a.message("jsjq: error: " + err.Error())
		return exitError
	}
	a.in.rt = a.rt
	next, stop := iter.Pull2(a.in.all())
	defer stop()

	if err := a.bindArgs(); err != nil {
		return usageError("%v", err)
	}
	prog, err := a.rt.compile(opts.filter)
	if err != nil {
		a.message(fmt.Sprintf("jsjq: error: %v\njsjq: 1 compile error", err))
		return exitCompile
	}

	code = a.process(prog)
	if readFailed && !a.halted() {
		code = exitUsage
	}
	return code
}

func (a *app) halted() bool { return a.rt.halted != nil }

// process applies the filter to every input and returns the exit code.
func (a *app) process(prog *goja.Program) int {
	code := exitOK
	apply := func(v goja.Value) {
		code = exitOK
		if err := a.rt.eval(prog, v, a.emit); err != nil && !a.halted() {
			suffix, msg := a.rt.describe(err)
			a.message(fmt.Sprintf("jsjq: error (at %s)%s: %s", a.in.location(), suffix, msg))
			code = exitError
		}
	}

	if a.opts.nullInput {
		apply(goja.Null())
	} else {
		for !a.halted() {
			v := a.rt.peeked // left over by a partially consumed inputs()
			a.rt.peeked = nil
			if v == nil {
				var err error
				if v, err = a.rt.host.next(); err != nil {
					a.message("jsjq: parse error: " + err.Error())
					code = exitError
					break
				}
			}
			if v == nil {
				break
			}
			apply(v)
		}
	}

	if h := a.rt.halted; h != nil {
		if h.message != "" {
			a.out.Flush()
			io.WriteString(a.stderr, h.message)
		}
		return h.code
	}
	if code == exitOK && a.opts.exitStatus {
		switch a.last {
		case "":
			return exitNoOutput
		case "null", "false":
			return exitFalsy
		}
	}
	return code
}

// message writes a line to stderr, keeping it in order with the output.
func (a *app) message(line string) {
	a.out.Flush()
	fmt.Fprintln(a.stderr, line)
}

func (a *app) emit(v goja.Value) error {
	if a.opts.interactive {
		var err error
		if v, err = explore(a.rt, v); err != nil || v == nil {
			return err
		}
	}
	text, err := a.rt.toJSON(v)
	if err != nil {
		return err
	}
	a.last = text

	isString := text[0] == '"'
	switch {
	case a.opts.typeOnly:
		text = typeName(text)
	case a.opts.raw && isString && !a.opts.ascii:
		text = unquote(text)
		if a.opts.raw0 && strings.Contains(text, "\x00") {
			return errors.New("Cannot dump a string containing NUL with --raw-output0 option")
		}
	default:
		text = a.print.format(text)
	}

	if a.opts.seq {
		a.out.WriteByte(0x1e)
	}
	a.out.WriteString(text)
	switch {
	case a.opts.raw0:
		a.out.WriteByte(0)
	case !a.opts.join:
		a.out.WriteByte('\n')
	}
	// A buffered writer remembers its first error, so checking once is enough.
	_, err = a.out.Write(nil)
	if a.flush && err == nil {
		err = a.out.Flush()
	}
	if err != nil {
		a.rt.stop(exitUsage, "") // run reports the error
	}
	return nil
}

func typeName(jsonText string) string {
	switch jsonText[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

// bindArgs defines $ARGS and a $name variable for each named argument.
func (a *app) bindArgs() error {
	vm := a.rt.vm
	named := vm.NewObject()
	seen := map[string]bool{}
	for _, arg := range a.opts.named {
		var value goja.Value
		switch arg.kind {
		case "arg":
			value = a.rt.str(arg.value)
		case "argjson":
			var err error
			if value, err = a.rt.parse(arg.value); err != nil {
				return errors.New("invalid JSON text passed to --argjson")
			}
		default:
			text, err := os.ReadFile(arg.value)
			if err != nil {
				return fmt.Errorf("Bad JSON in --%s %s %s: Could not open %s: %s", arg.kind, arg.name, arg.value, arg.value, reason(err))
			}
			if arg.kind == "rawfile" {
				value = a.rt.str(string(text))
				break
			}
			values, err := readAllJSON(a.rt, text)
			if err != nil {
				return fmt.Errorf("Bad JSON in --%s %s %s: %v", arg.kind, arg.name, arg.value, err)
			}
			value = vm.NewArray(values...)
		}
		if seen[arg.name] { // like in jq, the first one wins
			continue
		}
		seen[arg.name] = true
		if err := named.Set(arg.name, value); err != nil {
			return err
		}
		if err := vm.Set("$"+arg.name, value); err != nil {
			return err
		}
	}

	positional := []any{}
	for _, arg := range a.opts.posArgs {
		value := a.rt.str(arg.value)
		if arg.isJSON {
			var err error
			if value, err = a.rt.parse(arg.value); err != nil {
				return errors.New("invalid JSON text passed to --jsonargs")
			}
		}
		positional = append(positional, value)
	}

	args := vm.NewObject()
	if err := args.Set("positional", vm.NewArray(positional...)); err != nil {
		return err
	}
	if err := args.Set("named", named); err != nil {
		return err
	}
	return vm.Set("$ARGS", args)
}
