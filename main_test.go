package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type result struct {
	out, err string
	code     int
}

func jsjq(stdin string, args ...string) result {
	var out, errOut bytes.Buffer
	code := run(args, strings.NewReader(stdin), &out, &errOut)
	return result{out.String(), errOut.String(), code}
}

func writeFile(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFilters(t *testing.T) {
	const abc = `{"data": {"a": 1, "b": 2, "c": 3}}`
	for _, c := range []struct{ stdin, filter, want string }{
		{`{"data": [1, 2, 3]}`, `.data.map(x => x*2)`, "[2,4,6]\n"},
		{`{"data": [1, 2, 2, 3]}`, `.data.compact()`, "[1,2,3]\n"},
		{abc, `.data.listKeys()`, "[\"a\",\"b\",\"c\"]\n"},
		{abc, `.data.listValues()`, "[1,2,3]\n"},
		{abc, `.data.listEntries()`, "[[\"a\",1],[\"b\",2],[\"c\",3]]\n"},
		{abc, `.data.stringify()`, `"{\"a\":1,\"b\":2,\"c\":3}"` + "\n"},
		{`{"constructor": 1, "__proto__": 2}`, `.`, `{"constructor":1,"__proto__":2}` + "\n"},
		// A document may span lines, and a line may hold several documents.
		{"{\n \"a\": 1\n}\n{\"a\":2} {\"a\":3}", `.a`, "1\n2\n3\n"},
		// Missing members are null, even when they name inherited methods.
		{`{}`, `.a`, "null\n"},
		{`{}`, `.toString`, "null\n"},
		// Helpers don't show up while enumerating.
		{`{"a":1}`, `(() => { const r = []; for (const k in .) r.push(k); return r })()`, "[\"a\"]\n"},
		{`{"a":[1,2]}`, `.a.values()`, "1\n2\n"},
		{`{"a":[1,2]}`, `(function*() { yield 1; yield empty; yield 2 })()`, "1\n2\n"},
		{`1 2 3`, `. % 2 ? . : empty`, "1\n3\n"},
		{`1 2 3 4`, `[., input()]`, "[1,2]\n[3,4]\n"},
		{`1 2 3 4`, `. + [...inputs()].length`, "4\n"},
		{`1 2 3 4`, `inputs().next().value`, "2\n4\n"},
		{`{"a":1}`, `.a // comment`, "1\n"},
		{"\uFEFF1", `.`, "1\n"},
		{`null`, `1/0`, "null\n"},
		{`{"a\u00e9\n" : [ -0 , 1.5e3, 1E400, 9007199254740993 , true,false ] , "b":{ } }`, `.`,
			`{"aé\n":[0,1500,null,9007199254740992,true,false],"b":{}}` + "\n"},
		{`{"a":1,"stringify":2,"a":3}`, `.`, `{"a":3,"stringify":2}` + "\n"},
	} {
		got := jsjq(c.stdin, "-c", c.filter)
		if got.out != c.want || got.code != 0 {
			t.Errorf("%s on %s:\n got %+v\nwant %q", c.filter, c.stdin, got, c.want)
		}
	}
}

func TestCommandLine(t *testing.T) {
	file := writeFile(t, "a.json", `{"a": 1}`)
	prog := writeFile(t, "p.js", "#!/usr/bin/env -S jsjq -f\n// comment\n.a + 1\n")
	for name, c := range map[string]struct {
		args  []string
		stdin string
		want  result
	}{
		"file":             {[]string{".a", file}, "", result{"1\n", "", 0}},
		"JSON argument":    {[]string{".a", `{"a":2}`}, "", result{"2\n", "", 0}},
		"dash is stdin":    {[]string{".a", "-", file}, `{"a":0}`, result{"0\n1\n", "", 0}},
		"options anywhere": {[]string{"-r", ".a", file, "-t"}, "", result{"number\n", "", 0}},
		"from file":        {[]string{"-f", prog, file}, "", result{"2\n", "", 0}},
		"type":             {[]string{"-t", "."}, `1 "" [] {} null true`, result{"number\nstring\narray\nobject\nnull\nboolean\n", "", 0}},
		"missing file": {[]string{".a", "nofile", file}, "",
			result{"1\n", "jsjq: error: Could not open file nofile: no such file or directory\n", 2}},
		"unknown option": {[]string{"-nZ", "1"}, "",
			result{"", "jsjq: Unknown option -nZ\nUse jsjq --help for help with command-line options.\n", 2}},
		"runtime error continues": {[]string{".a.b"}, "{}\n{\"a\":{\"b\":1}}",
			result{"1\n", "jsjq: error (at <stdin>:1): TypeError: Cannot read property 'b' of undefined\n", 0}},
		"overridden helper": {[]string{".stringify()"}, `{"stringify":123}`,
			result{"", "jsjq: error (at <stdin>:0): TypeError: Value is not an object: 123\n", 5}},
		"thrown object": {[]string{"-n", "error({a:1})"}, "",
			result{"", "jsjq: error (at <unknown>) (not a string): {\"a\":1}\n", 5}},
		"parse error": {[]string{"-c", "."}, "{\"a\":1}\n\n [1,}",
			result{"{\"a\":1}\n", "jsjq: parse error: invalid character '}' looking for beginning of value at line 3, column 5\n", 5}},
		"truncated": {[]string{"."}, `1 {`,
			result{"1\n", "jsjq: parse error: Unfinished JSON term at line 1, column 3\n", 5}},
		"debug":      {[]string{"-n", "debug(1) + 1"}, "", result{"2\n", "[\"DEBUG:\",1]\n", 0}},
		"halt":       {[]string{". > 1 ? halt() : ."}, "1 2 3", result{"1\n", "", 0}},
		"halt_error": {[]string{"-n", "(() => { try { halt_error('bye', 7) } catch { return 1 } })()"}, "", result{"", "bye", 7}},
		"no sandbox escape": {[]string{"-n", "process.exit(1)"}, "",
			result{"", "jsjq: error (at <unknown>): ReferenceError: process is not defined\n", 5}},
		"stack overflow": {[]string{"-n", "(function f() { return f() })()"}, "",
			result{"", "jsjq: error (at <unknown>): RangeError: Maximum call stack size exceeded\n", 5}},
		"cyclic result": {[]string{"-n", "(() => { const a = []; a.push(a); return a })()"}, "",
			result{"", "jsjq: error (at <unknown>): TypeError: Converting circular structure to JSON\n", 5}},
	} {
		got := jsjq(c.stdin, c.args...)
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, c.want)
		}
	}

	if got := jsjq("", ".data; process.exit(1)"); got.code != exitCompile {
		t.Errorf("statements must be rejected, got %+v", got)
	}
	if got := jsjq("[1]", "-i", "."); got.code != exitUsage {
		t.Errorf("interactive mode without a terminal must fail, got %+v", got)
	}
}

// TestSameAsJq runs filters meaning the same in both languages through jq and
// jsjq, expecting identical output and exit codes.
func TestSameAsJq(t *testing.T) {
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq is not installed")
	}
	version, _ := exec.Command(jq, "--version").Output()
	if v := string(version); !strings.HasPrefix(v, "jq-1.7") {
		t.Skipf("expectations are for jq 1.7, found %s", v)
	}
	const doc = `{"b":[1,{},[],[2,"x"]],"a":{"d":null,"c":true,"e":false},"s":"é😀\u007f\n\"","z":{}}`
	raw := writeFile(t, "raw.txt", "l1\nl2\n")
	nums := writeFile(t, "nums.json", "1 2\n")

	for _, c := range []struct {
		stdin string
		args  []string
	}{
		{doc, []string{"."}},
		{doc, nil},
		{doc, []string{"-c", "."}},
		{doc, []string{"-S", "."}},
		{doc, []string{"-Sc", "."}},
		{doc, []string{"-a", "."}},
		{doc, []string{"--tab", "."}},
		{doc, []string{"--indent", "0", "."}},
		{doc, []string{"--indent", "3", "."}},
		{doc, []string{"--indent", "-1", "."}},
		{doc, []string{"-c", "--tab", "."}},
		{doc, []string{"--tab", "-c", "."}},
		{doc, []string{"-C", "."}},
		{doc, []string{"-Cc", "."}},
		{doc, []string{"-CS", "."}},
		{doc, []string{"-CM", "."}},
		{doc, []string{"-r", ".s"}},
		{doc, []string{"-j", ".s"}},
		{doc, []string{"-ar", ".s"}},
		{doc, []string{"--raw-output0", ".s"}},
		{"\x1e" + doc, []string{"--seq", ".b"}},
		{doc, []string{"-c", "{a: .a, x: [.b[0], .z]}"}},
		{doc, []string{"-c", `[.b.[1], ."s"]`}},
		{doc, []string{"-c", "--stream", "."}},
		{doc, []string{"-cs", "--stream", "."}},
		{`3 [] {"a":[1,{"b":[]}]}`, []string{"-c", "--stream", "."}},
		{"\x1e1\n\x1e2\n", []string{"--seq", "."}},
		{"1 2 3", []string{"-cs", "."}},
		{"", []string{"-cs", "."}},
		{"", []string{"."}},
		{"a\nb", []string{"-R", "."}},
		{"a\r\n\nb\n", []string{"-R", "."}},
		{"a\nb\n", []string{"-Rs", "."}},
		{"null", []string{"-e", "."}},
		{"1 false", []string{"-e", "."}},
		{"false 1", []string{"-e", "."}},
		{"", []string{"-e", "."}},
		{"", []string{"-ne", "empty"}},
		{"", []string{"-nc", "$ARGS", "--arg", "a", "1", "--argjson", "b", `{"x":[1]}`, "--args", "x", "--", "-z"}},
		{"", []string{"-nc", "$ARGS.positional", "--args", "x", "--jsonargs", "1", `{"a":2}`}},
		{"", []string{"-n", "--arg", "a", "1", "--arg", "a", "2", "$a"}},
		{"", []string{"-nc", "--slurpfile", "s", nums, "--rawfile", "r", raw, "[$s, $r]"}},
		{"", []string{"-n", "--", ".", raw}},
		{"", []string{".", nums, nums}},
		{"", []string{".", "/nonexistent", raw + "x"}},
		{"", []string{".", "/"}},
		{"", []string{"-n", "--indent", "9", "."}},
		{"", []string{"-n", "--arg", "a"}},
		{"", []string{"-n", "--foo", "."}},
		{"", []string{"-n", "--argjson", "a", "{", "."}},
		{"", []string{"-n", "--jsonargs", ".", "{"}},
		{"1 }", []string{"."}},
		{"[1", []string{"."}},
		{"", []string{"-n", "1 +"}},
	} {
		cmd := exec.Command(jq, c.args...)
		cmd.Stdin = strings.NewReader(c.stdin)
		want, _ := cmd.Output()
		got := jsjq(c.stdin, c.args...)
		if got.out != string(want) || got.code != cmd.ProcessState.ExitCode() {
			t.Errorf("%q on %q:\n got %q, exit %d, stderr %q\nwant %q, exit %d",
				c.args, c.stdin, got.out, got.code, got.err, want, cmd.ProcessState.ExitCode())
		}
	}
}

func TestStreamErrors(t *testing.T) {
	got := jsjq(`1 {"a":[2`, "-c", "--stream-errors", ".")
	want := "[[],1]\n[[\"a\",0],2]\n[\"Unfinished JSON term at line 1, column 9\",[\"a\",0]]\n"
	if got.out != want || got.code != 0 {
		t.Errorf("got %+v, want %q", got, want)
	}
}

func TestColorsFromEnvironment(t *testing.T) {
	t.Setenv("JQ_COLORS", "0;31")
	if got := jsjq("null", "-C", "."); got.out != "\x1b[0;31mnull\x1b[0m\n" {
		t.Errorf("got %q", got.out)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken") }

func TestWriteErrorStopsFilter(t *testing.T) {
	var errOut bytes.Buffer
	code := run([]string{"-n", "(function*() { while (true) yield 1 })()"}, strings.NewReader(""), brokenWriter{}, &errOut)
	if want := "jsjq: error: writing output failed: broken\n"; code != exitUsage || errOut.String() != want {
		t.Errorf("got exit %d, stderr %q", code, errOut.String())
	}
}
