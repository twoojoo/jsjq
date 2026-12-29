package main

import "testing"

func TestTranslateFilter(t *testing.T) {
	for in, want := range map[string]string{
		``:                          `$`,
		` `:                         `$`,
		`.`:                         `$`,
		`.a`:                        `$.a`,
		`.a.b`:                      `$.a.b`,
		`.[0]`:                      `$[0]`,
		`.a.[0].b`:                  `$.a[0].b`,
		`.["a b"]`:                  `$["a b"]`,
		`."a b"."c"`:                `$["a b"]["c"]`,
		`.a?."b c"`:                 `$.a?.["b c"]`,
		`.?.a?.[0]`:                 `$?.a?.[0]`,
		`{a: .a, b: [.b, .]}`:       `{a: $.a, b: [$.b, $]}`,
		`.a + .b`:                   `$.a + $.b`,
		`.a.map(x => x * .k)`:       `$.a.map(x => x * $.k)`,
		`[..., ....a, ...x.b]`:      `[..., ...$.a, ...x.b]`,
		`.5 + 1.5e+3 + .a`:          `.5 + 1.5e+3 + $.a`,
		`.a ?.5:.b`:                 `$.a ?.5:$.b`,
		`".a" + '.b'`:               `".a" + '.b'`,
		"`.a ${.a + `${.b}`} .c`.d": "`.a ${$.a + `${$.b}`} .c`.d",
		`.a.match(/[/.] .b/).c`:     `$.a.match(/[/.] .b/).c`,
		`.a / .b / .c`:              `$.a / $.b / $.c`,
		`(.a) / .b`:                 `($.a) / $.b`,
		`x => { return .a }`:        `x => { return $.a }`,
		`.return / .typeof`:         `$.return / $.typeof`,
		`typeof .a`:                 `typeof $.a`,
		`.a // .b`:                  `$.a // .b`,
		`.a /* .b */ .c`:            `$.a /* .b */ .c`,
		".a\n  .map(x => x)":        "$.a\n  .map(x => x)",
		`$x.b + $.c`:                `$x.b + $.c`,
		`.é`:                        `$.é`,
		`"unterminated`:             `"unterminated`,
		"`unterminated ${":          "`unterminated ${",
		`/unterminated`:             `/unterminated`,
		`"a\".b"`:                   `"a\".b"`,
	} {
		if got := translateFilter(in); got != want {
			t.Errorf("translateFilter(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}
