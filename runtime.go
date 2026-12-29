package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/dop251/goja"
)

//go:embed prelude.js
var preludeSource string

// haltSignal is raised by halt() and halt_error() to stop the whole program.
type haltSignal struct {
	code    int
	message string
}

func (h *haltSignal) Error() string { return "halted" }

// host is what the JavaScript side needs from the command line program.
type host struct {
	next     func() (goja.Value, error) // nil value at the end of the inputs
	filename func() string
	debug    func(line string)
}

type runtime struct {
	vm        *goja.Runtime
	stringify goja.Callable
	empty     goja.Value
	halted    *haltSignal
	peeked    goja.Value
	host      host
}

func newRuntime(h host) (*runtime, error) {
	vm := goja.New()
	vm.SetMaxCallStackSize(10000)
	rt := &runtime{vm: vm, host: h, empty: vm.NewObject()}

	// Keep a private reference: filters may overwrite the JSON object.
	jsonObj := vm.Get("JSON").ToObject(vm)
	rt.stringify, _ = goja.AssertFunction(jsonObj.Get("stringify"))

	setup, err := vm.RunScript("prelude.js", preludeSource)
	if err != nil {
		return nil, err
	}
	call, _ := goja.AssertFunction(setup)
	this := vm.NewObject()
	if err := this.Set("__host", map[string]any{"input": rt.jsInput, "hasInput": rt.jsHasInput}); err != nil {
		return nil, err
	}
	if _, err := call(this); err != nil {
		return nil, err
	}

	env := vm.NewObject()
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
			if err := env.Set(k, v); err != nil {
				return nil, err
			}
		}
	}
	for name, value := range map[string]any{
		"empty":          rt.empty,
		"env":            env,
		"$ENV":           env,
		"debug":          rt.jsDebug,
		"halt":           rt.jsHalt,
		"halt_error":     rt.jsHaltError,
		"input_filename": rt.jsInputFilename,
	} {
		if err := vm.Set(name, value); err != nil {
			return nil, err
		}
	}
	return rt, nil
}

func (rt *runtime) str(s string) goja.Value {
	return rt.vm.ToValue(strings.ToValidUTF8(s, "\uFFFD"))
}

// toJSON serializes a value; what JSON cannot represent becomes null.
func (rt *runtime) toJSON(v goja.Value) (string, error) {
	if v == nil {
		return "null", nil
	}
	res, err := rt.stringify(goja.Undefined(), v)
	if err != nil {
		return "", err
	}
	if goja.IsUndefined(res) {
		return "null", nil
	}
	return res.String(), nil
}

func (rt *runtime) compile(filter string) (*goja.Program, error) {
	return goja.Compile("<filter>", "("+translateFilter(filter)+"\n)", false)
}

// eval runs prog against input, emitting each result. Iterators and generators
// produce one result per item; anything else produces exactly one.
func (rt *runtime) eval(prog *goja.Program, input goja.Value, emit func(goja.Value) error) error {
	if err := rt.vm.Set(inputVar, input); err != nil {
		return err
	}
	err := rt.run(prog, emit)
	if rt.halted != nil {
		return rt.halted
	}
	return err
}

func (rt *runtime) run(prog *goja.Program, emit func(goja.Value) error) error {
	v, err := rt.vm.RunProgram(prog)
	if err != nil {
		return err
	}
	send := func(v goja.Value) error {
		if rt.halted != nil {
			return rt.halted
		}
		if v == rt.empty {
			return nil
		}
		return emit(v)
	}

	next, obj := rt.iterator(v)
	if next == nil {
		return send(v)
	}
	for {
		step, err := next(obj)
		if err != nil {
			return err
		}
		res, ok := step.(*goja.Object)
		if !ok {
			return errors.New("iterator result is not an object")
		}
		if done := res.Get("done"); done != nil && done.ToBoolean() {
			return nil
		}
		if err := send(res.Get("value")); err != nil {
			return err
		}
	}
}

// iterator returns v's next method if v is an iterator (not a mere iterable).
func (rt *runtime) iterator(v goja.Value) (goja.Callable, *goja.Object) {
	obj, ok := v.(*goja.Object)
	if !ok {
		return nil, nil
	}
	if _, ok := goja.AssertFunction(obj.GetSymbol(goja.SymIterator)); !ok {
		return nil, nil
	}
	next, _ := goja.AssertFunction(obj.Get("next"))
	return next, obj
}

// describe formats an evaluation error the way jq does: suffix goes right after
// the location, message after the colon.
func (rt *runtime) describe(err error) (suffix, message string) {
	var overflow *goja.StackOverflowError
	if errors.As(err, &overflow) {
		return "", "RangeError: Maximum call stack size exceeded"
	}
	var exc *goja.Exception
	if !errors.As(err, &exc) {
		return "", err.Error()
	}
	v := exc.Value()
	if obj, ok := v.(*goja.Object); ok && obj.ClassName() == "Error" {
		return "", obj.String()
	}
	if _, ok := v.Export().(string); ok {
		return "", v.String()
	}
	text, jsonErr := rt.toJSON(v)
	if jsonErr != nil {
		text = "unserializable value"
	}
	return " (not a string)", text
}

func (rt *runtime) throw(err error) {
	var exc *goja.Exception
	if errors.As(err, &exc) {
		panic(exc.Value())
	}
	panic(rt.vm.ToValue(err.Error()))
}

func (rt *runtime) jsHasInput() bool {
	if rt.peeked == nil {
		v, err := rt.host.next()
		if err != nil {
			rt.throw(err)
		}
		rt.peeked = v
	}
	return rt.peeked != nil
}

func (rt *runtime) jsInput() goja.Value {
	if !rt.jsHasInput() {
		rt.throw(errors.New("No more inputs"))
	}
	v := rt.peeked
	rt.peeked = nil
	return v
}

func (rt *runtime) jsInputFilename() goja.Value {
	if name := rt.host.filename(); name != "" {
		return rt.str(name)
	}
	return goja.Null()
}

func (rt *runtime) jsDebug(call goja.FunctionCall) goja.Value {
	v := call.Argument(0)
	text, err := rt.toJSON(v)
	if err != nil {
		rt.throw(err)
	}
	rt.host.debug(fmt.Sprintf(`["DEBUG:",%s]`, text))
	return v
}

func (rt *runtime) stop(code int, message string) {
	if rt.halted == nil {
		rt.halted = &haltSignal{code, message}
		rt.vm.Interrupt(rt.halted)
	}
}

func (rt *runtime) jsHalt() { rt.stop(exitOK, "") }

// halt_error(value = $, code = 5): strings are printed raw, without a newline.
func (rt *runtime) jsHaltError(call goja.FunctionCall) goja.Value {
	v := rt.vm.Get(inputVar)
	if len(call.Arguments) > 0 {
		v = call.Argument(0)
	}
	code := exitError
	if len(call.Arguments) > 1 {
		code = int(call.Argument(1).ToInteger())
	}
	text, err := rt.toJSON(v)
	if err != nil {
		rt.throw(err)
	}
	if strings.HasPrefix(text, `"`) {
		text = unquote(text)
	} else {
		text += "\n"
	}
	rt.stop(code, text)
	return goja.Undefined()
}

func unquote(s string) string {
	var out string
	if json.Unmarshal([]byte(s), &out) != nil {
		return s
	}
	return out
}
