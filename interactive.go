package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"charm.land/huh/v2"
	"github.com/dop251/goja"
)

// arity tells whether a method needs its arguments to be asked for.
type arity int

const (
	none arity = iota
	optional
	required
)

// Methods offered by the explorer.
var (
	arrayMethods = map[string]arity{
		"at":            optional,
		"compact":       none,
		"concat":        optional,
		"every":         required,
		"filter":        required,
		"find":          required,
		"findIndex":     required,
		"findLast":      required,
		"findLastIndex": required,
		"flat":          optional,
		"flatMap":       required,
		"includes":      optional,
		"indexOf":       optional,
		"join":          optional,
		"lastIndexOf":   optional,
		"map":           required,
		"reduce":        required,
		"reduceRight":   required,
		"reverse":       none,
		"slice":         optional,
		"some":          required,
		"sort":          optional,
		"splice":        optional,
		"stringify":     none,
		"with":          required,
	}
	objectMethods = map[string]arity{
		"listEntries": none, "listKeys": none, "listValues": none, "stringify": none,
	}
)

type choice struct {
	kind string // "print", "exit", "member" or "method"
	name string
}

// explore lets the user walk through v and returns the chosen value, or nil if
// the user quits. Menus go to stderr so that stdout only carries the result.
func explore(rt *runtime, v goja.Value) (goja.Value, error) {
	path := "."
	for {
		obj, ok := v.(*goja.Object)
		if !ok || len(obj.Keys()) == 0 {
			return v, nil
		}
		isArray := obj.ClassName() == "Array"

		options := []huh.Option[choice]{
			huh.NewOption("!print", choice{kind: "print"}),
			huh.NewOption("!exit", choice{kind: "exit"}),
		}
		keys := obj.Keys()
		for _, key := range keys {
			label := "[prop] " + key
			if isArray {
				label = "[idx] " + key
			}
			options = append(options, huh.NewOption(label+"  "+preview(rt, obj.Get(key)), choice{"member", key}))
		}
		methods := objectMethods
		if isArray {
			methods = arrayMethods
			options = append(options, huh.NewOption(fmt.Sprintf("[prop] length  %d", len(keys)), choice{"member", "length"}))
		}
		var names []string
		for name := range methods {
			if isArray || !slices.Contains(keys, name) {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		for _, name := range names {
			options = append(options, huh.NewOption("[func] "+name+"()", choice{"method", name}))
		}

		var picked choice
		err := ask(huh.NewSelect[choice]().Title(path).Options(options...).Height(20).Value(&picked))
		if errors.Is(err, huh.ErrUserAborted) || picked.kind == "exit" {
			rt.stop(exitOK, "")
			return nil, nil
		}
		if err != nil {
			return nil, err
		}

		switch picked.kind {
		case "print":
			return v, nil
		case "member":
			v = obj.Get(picked.name)
			if isArray && picked.name != "length" {
				path += "[" + picked.name + "]" // ".[0]" at the root, as in jq
			} else {
				path = strings.TrimSuffix(path, ".") + "." + picked.name
			}
		case "method":
			var arg string
			if need := methods[picked.name]; need != none {
				err := ask(huh.NewInput().Title(path + " → " + picked.name + "( … )").Value(&arg).
					Validate(func(arg string) error {
						if need == required && strings.TrimSpace(arg) == "" {
							return errors.New(picked.name + "() requires arguments")
						}
						_, err := rt.compile("." + picked.name + "(" + arg + ")")
						return err
					}))
				if errors.Is(err, huh.ErrUserAborted) {
					continue
				}
				if err != nil {
					return nil, err
				}
			}
			call := "." + picked.name + "(" + arg + ")"
			prog, err := rt.compile(call)
			if err != nil {
				return nil, err
			}
			// Not eval: the outer filter may still be producing results.
			saved := rt.vm.Get(inputVar)
			rt.vm.Set(inputVar, v)
			v, err = rt.vm.RunProgram(prog)
			rt.vm.Set(inputVar, saved)
			if err != nil {
				return nil, err
			}
			path = strings.TrimSuffix(path, ".") + call
		}
	}
}

func ask(field huh.Field) error {
	return huh.NewForm(huh.NewGroup(field)).WithOutput(os.Stderr).Run()
}

func preview(rt *runtime, v goja.Value) string {
	const maxLen = 30
	text, err := rt.toJSON(v)
	if err != nil {
		return ""
	}
	if r := []rune(text); len(r) > maxLen {
		text = string(r[:maxLen]) + "…"
	}
	return text
}
