# jsjq - jq with JavaScript syntax

[![Test Status](https://github.com/twoojoo/jsjq/actions/workflows/test.yml/badge.svg)](https://github.com/twoojoo/jsjq/actions)
[![Release Status](https://github.com/twoojoo/jsjq/actions/workflows/release.yml/badge.svg)](https://github.com/twoojoo/jsjq/actions)

The command line interface of [jq](https://jqlang.org), with JavaScript
expressions as filters. It is a single binary written in Go; filters run in
[goja](https://github.com/dop251/goja), an embedded JavaScript engine, with no
access to files, network or processes (they can read environment variables, as
in jq).

```bash
$ echo '{"data": [1, 2, 3]}' | jsjq -c '.data.map(x => x * 2)'
[2,4,6]
```

## Install

Download a binary from the [releases](https://github.com/twoojoo/jsjq/releases), or:

```bash
go install github.com/twoojoo/jsjq@latest
```

## Usage

```bash
jsjq [options] <filter> [file...]

jsjq '.data' a.json b.json          # files
curl -s https://… | jsjq '.data'    # standard input (also "-")
jsjq '.data' '{"data": [1, 2, 3]}'  # JSON text, if no such file exists (jsjq only)
```

The input can be any sequence of JSON values, one per line or not. The filter
runs once for each of them.

## Filters

A filter is a JavaScript expression in which a **leading dot refers to the
input**. The input is also available as `$`.

| jq | jsjq |
| --- | --- |
| `.`, `.a.b`, `.[0]`, `."a b"` | the same |
| `{x: .a, y: [.b, .c]}` | the same |
| `.a?.b` | the same: `null` if `.a` is missing |
| `.a \| length` | `.a.length` |
| `.a \| map(. * 2)` | `.a.map(x => x * 2)` |
| `map(select(.n > 1))` | `.filter(x => x.n > 1)` |
| `.a[]` | `.a.values()` |
| `keys_unsorted` | `.listKeys()` |
| `[inputs]` | `[...inputs()]` |

- A missing value (`undefined`) is output as `null`.
- An iterator or generator outputs each of its items; `empty` outputs nothing:
  `. > 1 ? . : empty`.
- Inside a callback a leading dot is still the *whole* input:
  `.items.map(i => i.price * .rate)`.

Extra methods (input properties with the same name take precedence):

- objects and arrays: `.listKeys()`, `.listValues()`, `.listEntries()`, `.stringify()`
- arrays: `.compact()` removes duplicates

Extra functions and variables: `input()`, `inputs()`, `input_filename()`,
`debug(value)`, `error(value)`, `halt()`, `halt_error(value, code)`, `empty`,
`env` / `$ENV`, `$ARGS`, and `$name` for each named argument.

## Options

All jq 1.7 options work the same way, except `-L` (there are no modules). See
`jsjq --help` for the list. jsjq adds:

- `-t`, `--type`: output the type of each result instead of its value
- `-i`, `--interactive`: explore each result with menus, then output the chosen value

As in jq, short options can be combined (`-nr`), options can follow operands,
and `--` ends them. `NO_COLOR` and `JQ_COLORS` are honored.

Exit codes are jq's: `0` success, `1` / `4` last output falsy / no output (with
`-e`), `2` usage or file error, `3` invalid filter, `5` filter or input error.

## Differences from jq due to JavaScript

- Numbers are doubles: integers beyond 2^53 lose precision, even with `.`.
- Integer-like object keys (`"10"`) come first, in ascending order.
- Reading a member of `null` is an error; use `?.`.

Input files are also read separately: jq joins the end of one with the start of
the next.

## Migrating from the Node.js version (0.0.x)

- Not published on npm anymore.
- A filter starting with `[` is now an array, as in jq: write `.[0]`, not `[0]`.
- Missing values output `null` instead of nothing.
- `-r` is back.

## Development

```bash
go test ./...   # also compares with jq, if version 1.7 is installed
```
