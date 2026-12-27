package yqlib

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	yaml "go.yaml.in/yaml/v4"
)

var sortKeysOperatorScenarios = []expressionScenario{
	{
		description: "Sort keys of map",
		document:    `{c: frog, a: blah, b: bing}`,
		expression:  `sort_keys(.)`,
		expected: []string{
			"D0, P[], (!!map)::{a: blah, b: bing, c: frog}\n",
		},
	},
	{
		description: "Sort keys of map",
		skipDoc:     true,
		document:    `{c: frog, a: zoo}`,
		expression:  `sort_keys(.)[]`,
		expected: []string{
			"D0, P[a], (!!str)::zoo\n",
			"D0, P[c], (!!str)::frog\n",
		},
	},
	{
		skipDoc:    true,
		document:   `{c: frog}`,
		expression: `sort_keys(.d)`,
		expected: []string{
			"D0, P[], (!!map)::{c: frog}\n",
		},
	},
	{
		description: "Sort keys with an anchor",
		document:    "c: &c 0\na: *c\nb: 2",
		expression:  `sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::c: &c 0\na: *c\nb: 2\n"},
	},
	{
		description:    "Sort keys recursively",
		subdescription: "Note the array elements are left unsorted, but maps inside arrays are sorted",
		document:       `{bParent: {c: dog, array: [3,1,2]}, aParent: {z: donkey, x: [{c: yum, b: delish}, {b: ew, a: apple}]}}`,
		expression:     `sort_keys(..)`,
		expected: []string{
			"D0, P[], (!!map)::{aParent: {x: [{b: delish, c: yum}, {a: apple, b: ew}], z: donkey}, bParent: {array: [3, 1, 2], c: dog}}\n",
		},
	},
	{
		skipDoc:     true,
		description: "Nested anchors and merge aliases",
		document:    `{z: [{a: &base {z: 9, a: 1}}], y: &derived {<<: *base}, a: {<<: *derived}, b: 2}`,
		expression:  `sortKeys(..)`,
		expected:    []string{"D0, P[], (!!map)::{z: [{a: &base {a: 1, z: 9}}], y: &derived {<<: *base}, a: {<<: *derived}, b: 2}\n"},
	},
	{
		skipDoc:     true,
		description: "Aliases on either side of an anchor redefinition",
		document:    `{outside: &x one, map: {z: *x, y: &x two, c: *x, a: *x}, after: *x}`,
		expression:  `sort_keys(.map) | to_yaml | from_yaml | explode(.)`,
		expected:    []string{"D0, P[], (!!map)::{outside: one, map: {z: one, y: two, a: two, c: two}, after: two}\n"},
	},
	{
		skipDoc:     true,
		description: "Each alias can bring its own independent anchor forward",
		document:    "{y: &y 2, b: *y, z: &z 1, a: *z}",
		expression:  "sort_keys(.)",
		expected:    []string{"D0, P[], (!!map)::{z: &z 1, a: *z, y: &y 2, b: *y}\n"},
	},
	{
		skipDoc:     true,
		description: "Anchor on a mapping key",
		document:    `{&k z: three, a: *k}`,
		expression:  `sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::{&k z: three, a: *k}\n"},
	},
	{
		skipDoc:     true,
		description: "Alphabetical order where aliases already follow their anchors",
		document:    `{z: &unused 1, a: &used 4, c: *used, b: &alsoUnused 2}`,
		expression:  `sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::{a: &used 4, b: &alsoUnused 2, c: *used, z: &unused 1}\n"},
	},
	{
		skipDoc:     true,
		description: "Alias key and literal key with the same spelling",
		document:    `{z: &k actual, *k : &aliased one, k: &literal two, a: [*aliased, *literal]}`,
		expression:  `sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::{z: &k actual, *k: &aliased one, k: &literal two, a: [*aliased, *literal]}\n"},
	},
	{
		skipDoc:     true,
		description: "Last definition remains visible outside the sorted map",
		document:    `{map: {z: &x first, a: &x last}, after: *x}`,
		expression:  `sort_keys(.map) | to_yaml | from_yaml | .after | explode(.)`,
		expected:    []string{"D0, P[after], (!!str)::last\n"},
	},
	{
		skipDoc:     true,
		description: "The selected mapping's own anchor precedes its entries",
		document:    "map: &x {z: *x, c: &x inner, b: 2, a: *x}",
		expression:  "sort_keys(.map)",
		expected:    []string{"D0, P[], (!!map)::map: &x {z: *x, c: &x inner, a: *x, b: 2}\n"},
	},
	{
		skipDoc:     true,
		description: "Self-referential collection",
		document:    `{z: &self [*self], a: *self}`,
		expression:  `sort_keys(..)`,
		expected:    []string{"D0, P[], (!!map)::{z: &self [*self], a: *self}\n"},
	},
	{
		skipDoc:     true,
		description: "An assigned alias replaces the anchor on its old value",
		document:    `{a: &src 1, z: &q 2, b: &q 3, c: *src}`,
		expression:  `(.b alias = "src") | sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::{a: &src 1, b: *src, c: *src, z: &q 2}\n"},
	},
	{
		skipDoc:     true,
		description: "A merge can replace an earlier entry with an alias to a later one",
		document:    `{z: before}`,
		document2:   `{a: &anchor real, z: *anchor}`,
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | .z | explode(.)`,
		expected:    []string{"D0, P[z], (!!str)::real\n"},
	},
	{
		skipDoc:     true,
		description: "Merged aliases retain their source when inputs reuse an anchor name",
		document:    `{a: &x first, z: placeholder}`,
		document2:   `{b: &x second, z: *x}`,
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(..) | to_yaml | from_yaml | .z | explode(.)`,
		expected:    []string{"D0, P[z], (!!str)::second\n"},
	},
	{
		skipDoc:     true,
		description: "Sorting keeps a name-only alias ahead of a later redefinition",
		document:    `{a: placeholder, z: &x real}`,
		expression:  `(.a alias = "x") | sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::{a: *x, z: &x real}\n"},
	},
	{
		skipDoc:     true,
		description: "A newly assigned alias retains its preceding local declaration",
		document:    `{z: &x real, a: placeholder}`,
		expression:  `(.a alias = "x") | sort_keys(.) | to_yaml | from_yaml | .a | explode(.)`,
		expected:    []string{"D0, P[a], (!!str)::real\n"},
	},
	{
		skipDoc:     true,
		description: "An explicit value still overrides a merge key after sorting",
		document:    `{z: &x {v: base}, <<: *x, v: &v explicit, "!use": *v}`,
		expression:  `sort_keys(.) | to_yaml | from_yaml | .v`,
		expected:    []string{"D0, P[v], (!!str)::explicit\n"},
	},
	{
		skipDoc:     true,
		description: "Alphabetical order restores groups of bindings after a reversal",
		document:    `{a: {d: &x first}, b: {ref: *x, d: &x second}, c: *x}`,
		expression:  `to_entries | reverse | from_entries | sort_keys(.) | to_yaml | from_yaml | explode(.)`,
		expected:    []string{"D0, P[], (!!map)::a: {d: first}\nb: {ref: first, d: second}\nc: second\n"},
	},
	{
		skipDoc:     true,
		description: "Keys of different types with equal string values keep their own values",
		expression:  `"{z: late, 1: int, '1': string}" | from_yaml | sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::{1: int, '1': string, z: late}\n"},
	},
	{
		skipDoc:     true,
		description: "Self-contained bindings with the same name can change places",
		document:    "{z: [&x first, *x], a: [&x second, *x], zz: &x last}",
		expression:  "sort_keys(.)",
		expected:    []string{"D0, P[], (!!map)::{a: [&x second, *x], z: [&x first, *x], zz: &x last}\n"},
	},
	{
		skipDoc:     true,
		description: "A redefinition after the selected map hides its last definition",
		document:    "{map: {z: [&x first, *x], a: [&x second, *x]}, zz: &x last, after: *x}",
		expression:  "sort_keys(.map)",
		expected:    []string{"D0, P[], (!!map)::{map: {a: [&x second, *x], z: [&x first, *x]}, zz: &x last, after: *x}\n"},
	},
	{
		skipDoc:     true,
		description: "Merged entries with references between nested values",
		document:    "{z: {}, y: {}, a: placeholder}",
		document2:   "{z: {d: &x first}, y: {ref: *x, d: &x second}, a: *x}",
		expression:  ". as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | [.a, .y.ref] | explode(.)",
		expected:    []string{"D0, P[], (!!seq)::- second\n- first\n"},
	},
	{
		skipDoc:     true,
		description: "A copied anchor can acquire a different value",
		document:    "{src: &x 1, use: *x}",
		expression:  "{\"a\": .src, \"z\": (.src * 2), \"b\": .use} | sort_keys(.) | to_yaml | from_yaml | .b | explode(.)",
		expected:    []string{"D0, P[b], (!!int)::1\n"},
	},
	{
		skipDoc:     true,
		description: "Equal-valued anchors from different files remain distinct",
		document:    "{z: &x same, a: *x}",
		document2:   "{y: &x same, d: *x}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | .z = "updated" | [.a, .d] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- updated\n- same\n"},
	},
	{
		skipDoc:     true,
		description: "An anchor is visible before its children",
		document:    "{a: &x {d: &x inner}, z: *x}",
		expression:  "sort_keys(.) | to_yaml | from_yaml | .z | explode(.)",
		expected:    []string{"D0, P[z], (!!str)::inner\n"},
	},
	{
		skipDoc:     true,
		description: "A merged result retains a copy of the anchor from an earlier document",
		document:    "{z: &x first, a: *x}\n---\n{b: other}",
		expression:  "select(di == 1) * select(di == 0) | sort_keys(.) | to_yaml | from_yaml | .a | explode(.)",
		expected:    []string{"D0, P[a], (!!str)::first\n"},
	},
	{
		skipDoc:     true,
		description: "Two copies of the same definition keep their own following aliases",
		document:    "{src: &x same, use: *x}",
		expression:  `{"a": .src, "b": .use, "y": .src, "z": .use} | sort_keys(.) | to_yaml | from_yaml | .a = "updated" | [.b, .z] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- updated\n- same\n"},
	},
	{
		skipDoc:     true,
		description: "Reordering one of two copied maps preserves which copy an alias uses",
		document:    "{src: &x {z: 2, a: 1}, use: *x}",
		expression:  `{"z": .src, "m": .use, "a": .src} | sort_keys(.z) | sort_keys(.) | to_yaml | from_yaml | .z.a = 8 | .m.a`,
		expected:    []string{"D0, P[z a], (!!int)::8\n"},
	},
	{
		skipDoc:     true,
		description: "An overlapping merge retains two equal definitions and refers to the second",
		document:    "a: &x same\nz: placeholder",
		document2:   "b: &x same\nz: *x",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | .a = "first" | .b = "second" | .z | explode(.)`,
		expected:    []string{"D0, P[z], (!!str)::second\n"},
	},
	{
		skipDoc:     true,
		description: "Reordering typed keys preserves an alias to the same copied mapping",
		expression:  `"{src: &x {1: number, '1': string}, use: *x}" | from_yaml | {"z": [.src], "m": [.use], "a": [.src]} | .z[0] |= (to_entries | reverse | from_entries) | sort_keys(.) | to_yaml | from_yaml | .z[0] = "edited" | .m[0] | explode(.)`,
		expected:    []string{"D0, P[m 0], (!!str)::edited\n"},
	},
	{
		skipDoc:     true,
		description: "Reassigning an anchor name on the same node creates a new declaration",
		document:    "{src: &x same, use: *x}",
		expression:  `.src as $old | (.src anchor = "y") | (.src anchor = "x") | {"a": $old, "z": .use, "b": .src} | sort_keys(.) | to_yaml | from_yaml | .a = "first" | .b = "second" | .z | explode(.)`,
		expected:    []string{"D0, P[z], (!!str)::second\n"},
	},
	{
		skipDoc:     true,
		description: "A detached merged result uses its local declaration when assigned back into a map",
		document:    "{outer: &x old, map: {a: *x}}",
		expression:  `.outer as $d | .map |= (. * {"z": $d} | sort_keys(.)) | to_yaml | from_yaml | .outer = "outside" | .map.z = "inside" | .map.a | explode(.)`,
		expected:    []string{"D0, P[map a], (!!str)::inside\n"},
	},
	{
		skipDoc:     true,
		description: "Adding an unused anchor inside a copy preserves its alias binding",
		document:    "{src: &x [1], use: *x}",
		expression:  `{"z": .src} + {"m": .use} + {"a": .src} | .z[0] anchor = "extra" | sort_keys(.) | to_yaml | from_yaml | .z = "edited" | .m | explode(.)`,
		expected:    []string{"D0, P[m], (!!str)::edited\n"},
	},
	{
		skipDoc:     true,
		description: "Independent repeated declarations can sort before a declaration with an outside use",
		document:    "{z: [&x first, *x], b: [&x second, *x], y: &x last, a: *x}",
		expression:  "sort_keys(.)",
		expected:    []string{"D0, P[], (!!map)::{b: [&x second, *x], z: [&x first, *x], y: &x last, a: *x}\n"},
	},
	{
		skipDoc:     true,
		description: "Sorting sibling maps accounts for declarations in their joint output order",
		document:    "[{left: {z: 0, a: 0}, right: {z: 0, a: 0}}, {left: {a: &x one, z: &x two}, right: {a: *x, z: &x three}}]",
		expression:  ".[0] * .[1] | sort_keys(.[]) | to_yaml | from_yaml | .right.a | explode(.)",
		expected:    []string{"D0, P[0 right a], (!!str)::two\n"},
	},
	{
		skipDoc:     true,
		description: "A selector reading a previous sibling observes its sorted keys",
		document:    "{l: {z: 1, a: 0}, r: {z: 2, a: 0}}",
		expression:  `(.l, .r) | sort_keys(select((key == "l") or (parent.l | keys | .[0] == "a"))) | select(key == "l") | parent`,
		expected:    []string{"D0, P[], (!!map)::{l: {a: 0, z: 1}, r: {a: 0, z: 2}}\n"},
	},
	{
		skipDoc:     true,
		description: "A legacy YAML octal spelling unequal to its source preserves the source",
		document:    "src: &x 10\nuse: *x",
		expression:  `{"z": .src, "m": .use, "a": .src} | .z = ("010" | from_yaml) | sort_keys(.) | to_yaml | from_yaml | .m | explode(.)`,
		expected:    []string{"D0, P[m], (!!int)::10\n"},
	},
	{
		skipDoc:     true,
		description: "Copied floats with distinct exact decimal values keep the source",
		document:    "{src: &x 9007199254740992.0, use: *x}",
		expression:  `{"z": .src, "m": .use, "a": .src} | .z = ("9007199254740993.0" | from_yaml) | sort_keys(.) | to_yaml | from_yaml | .m | explode(.)`,
		expected:    []string{"D0, P[m], (!!float)::9007199254740992.0\n"},
	},
	{
		skipDoc:     true,
		description: "An edited copy with a negative zero keeps its separate declaration",
		document:    "src: &x 0.0\nuse: *x",
		expression:  `{"z": .src, "m": .use, "a": .src} | .z = ("-0.0" | from_yaml) | sort_keys(.) | to_yaml | from_yaml | .m | explode(.)`,
		expected:    []string{"D0, P[m], (!!float)::0.0\n"},
	},
	{
		skipDoc:     true,
		description: "A copied timestamp preserves fractional digits beyond nanosecond precision",
		document:    "src: &x !!timestamp 2024-01-02T03:04:05.1234567891Z\nuse: *x",
		expression:  `{"z": .src, "m": .use, "a": .src} | .z = ("!!timestamp 2024-01-02T03:04:05.1234567899Z" | from_yaml) | sort_keys(.) | to_yaml | from_yaml | .m | explode(.) | to_string`,
		expected:    []string{"D0, P[m], (!!str)::2024-01-02T03:04:05.1234567891Z\n"},
	},
	{
		skipDoc:     true,
		description: "A changed custom-tagged copy cannot replace the alias source",
		document:    "{src: &x !Ref blue, use: *x}",
		expression:  `{"z": .src, "m": .use, "a": .src} | .z = "green" | sort_keys(.) | to_yaml | from_yaml | .m | explode(.) | to_string`,
		expected:    []string{"D0, P[m], (!!str)::blue\n"},
	},
	{
		skipDoc:     true,
		description: "An attached sequence containing sibling maps inherits the outer declaration",
		document:    "outer: &x old\nmaps: [{a: *x}, {a: &y other, z: *y}]",
		expression:  `.outer as $d | .maps[0] += {"z": $d} | sort_keys(.maps[]) | to_yaml | from_yaml | .outer="outside" | .maps[0].z="inside" | .maps[0].a | explode(.)`,
		expected:    []string{"D0, P[maps 0 a], (!!str)::outside\n"},
	},
	{
		skipDoc:     true,
		description: "An attached mapping can sort an outer alias before a local copy",
		document:    "shadow: &x second\nouter: &x first\nref: *x\nmap: {}",
		expression:  `.map = {"m": .shadow, "a": .ref, "z": .outer} | sort_keys(.map) | to_yaml | from_yaml | .outer = "outside" | .map.z = "inside" | .map.a | explode(.)`,
		expected:    []string{"D0, P[map a], (!!str)::outside\n"},
	},
	{
		skipDoc:     true,
		description: "A selected merged map can use a definition in its enclosing document",
		document:    "[{outer: placeholder, map: {z: placeholder, a: placeholder}}, {outer: &x external, map: {a: *x, z: &x local}}]",
		expression:  ".[0] * .[1] | sort_keys(.map) | to_yaml | from_yaml | .map.a | explode(.)",
		expected:    []string{"D0, P[0 map a], (!!str)::external\n"},
	},
	{
		skipDoc:     true,
		description: "An outer anchor does not replace a retained definition from the other file",
		document:    "outside: &x first\nmap: {z: placeholder}",
		document2:   "map: {a: &x second, z: *x}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.map) | to_yaml | from_yaml | .map.z | explode(.)`,
		expected:    []string{"D0, P[map z], (!!str)::second\n"},
	},
	{
		skipDoc:     true,
		description: "Only the merged document is emitted",
		document:    "{a: &x first, z: *x}\n---\n{z: placeholder}",
		expression:  "select(di == 1) * select(di == 0) | sort_keys(.) | to_yaml | from_yaml | .z | explode(.)",
		expected:    []string{"D0, P[z], (!!str)::first\n"},
	},
	{
		skipDoc:     true,
		description: "A detached selection preserves aliases to an outer definition",
		document:    "outside: &x same\nmap: {z: *x, a: &x same, c: *x}",
		expression:  `.map |= (. * {} | sort_keys(.)) | to_yaml | from_yaml | .outside = "outside" | .map.a = "inside" | [.map.z, .map.c] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- outside\n- inside\n"},
	},
	{
		skipDoc:     true,
		description: "Reversed placeholders retain both equal definitions after merging",
		document:    "{d: placeholder, c: placeholder, b: placeholder, a: placeholder}",
		document2:   "{a: &x same, b: *x, c: &x same, d: *x}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | .a = "changed" | [.b, .d] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- changed\n- same\n"},
	},
	{
		skipDoc:     true,
		description: "Changing a definition's integer spelling preserves the binding",
		document:    "{z: &x 1, m: *x, a: &x 1, p: *x}",
		expression:  `. * {} | .z = 0x1 | sort_keys(.) | to_yaml | from_yaml | .z = 8 | [.m, .p] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- 8\n- 1\n"},
	},
	{
		skipDoc:     true,
		description: "Equal integer spellings in separate copies of one declaration",
		document:    "{src: &x 1, use: *x}",
		expression:  `{"z": .src, "m": .use, "a": .src} | .z = 0x1 | sort_keys(.) | to_yaml | from_yaml | .z = 8 | .m | explode(.)`,
		expected:    []string{"D0, P[m], (!!int)::8\n"},
	},
	{
		skipDoc:     true,
		description: "A usable alphabetical merge takes priority over an unused repeated name",
		document:    "{b: [], a: []}",
		document2:   "{a: [&x 11, &y first], b: [*x, &y second]}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(..) | to_yaml | from_yaml | .b[0] | explode(.)`,
		expected:    []string{"D0, P[b 0], (!!int)::11\n"},
	},
	{
		skipDoc:     true,
		description: "A retained nested use precedes the next declaration in its own entry",
		document:    "{y: {}, z: {}, a: placeholder}",
		document2:   "{z: {d: &x first}, y: {ref: *x, d: &x second}, a: *x}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | [.y.ref, .a] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- first\n- second\n"},
	},
	{
		skipDoc:     true,
		description: "A reference inside a recursively sorted entry precedes its local redefinition",
		document:    "{y: {}, z: {}, a: placeholder}",
		document2:   "{z: {d: &x first}, y: {ref: *x, d: &x second}, a: *x}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(..) | to_yaml | from_yaml | [.y.ref, .a] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- first\n- second\n"},
	},
	{
		skipDoc:     true,
		description: "A repaired name and a separate repeated name can both retain their bindings",
		document:    "{c: 0, b: 0}",
		document2:   "{a: [&x first, &y old], b: *x, c: [&x second, &y new]}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | .b | explode(.)`,
		expected:    []string{"D0, P[b], (!!str)::first\n"},
	},
	{
		skipDoc:     true,
		description: "An alias inside a sequence precedes a declaration which shadows its source",
		document:    "{d: 0, a: 0}",
		document2:   "{a: &x one, f: *x, d: [*x, &x two]}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | [.d[0], .f] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- one\n- one\n"},
	},
	{
		skipDoc:     true,
		description: "A repaired constrained order can cross an unused repeated declaration",
		document:    "{f: placeholder, e: placeholder, c: placeholder}",
		document2:   "{e: [&y real, &x first], f: [*y, &x second], c: [*y]}",
		expression:  `. as $item ireduce ({}; . * $item) | sort_keys(.) | to_yaml | from_yaml | [.c[0], .f[0]] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- real\n- real\n"},
	},
	{
		skipDoc:     true,
		description: "Repeated sorting of a copied anchored map",
		document:    "{a: &x {z: 2, b: 1}, y: *x}",
		expression:  ". * {} | sort_keys(..) | sort_keys(..) | to_yaml | from_yaml | .y | explode(.)",
		expected:    []string{"D0, P[y], (!!map)::{b: 1, z: 2}\n"},
	},
	{
		skipDoc:     true,
		description: "Sorting a merge still lets JSON read an alias from its source",
		document:    "[{a: &x first, use: [*x]}, {a: replacement}]",
		expression:  ".[0] * .[1] | sort_keys(.) | .use[0] | explode(.)",
		expected:    []string{"D0, P[0 use 0], (!!str)::first\n"},
	},
	{
		skipDoc:     true,
		description: "Copies of a self-contained anchored map still bind independently",
		document:    "{d: &x origin, u: *x}",
		expression:  `{"a": ., "b": .} | sort_keys(..) | to_yaml | from_yaml | .a.d = "updated" | [.a.u, .b.u] | explode(.)`,
		expected:    []string{"D0, P[], (!!seq)::- updated\n- origin\n"},
	},
}

func TestSortKeysOperatorScenarios(t *testing.T) {
	for _, tt := range sortKeysOperatorScenarios {
		testScenario(t, &tt)
	}
	documentOperatorScenarios(t, "sort-keys", sortKeysOperatorScenarios)
}

func TestSortKeysReversedSiblings(t *testing.T) {
	const input = "[{left: {z: 0, a: 0}, right: {z: 0, a: 0}}, {left: {a: &x one, z: &x two}, right: {a: *x, z: &x three}}]"
	for _, selector := range []string{
		`..`, `select(.)`, `select(kind == "map")`, `select(kind == "map" and true)`,
		`select(has("z"))`, `select(length > 0)`, `select(keys | length == 2)`,
		`select((key == "left") or (key == "right"))`, `select(.a != null)`,
	} {
		t.Run(selector, func(t *testing.T) {
			testScenario(t, &expressionScenario{
				document:   input,
				expression: `.[0] * .[1] | (.right, .left) | sort_keys(` + selector + `) | select(key == "left") | parent | to_yaml | from_yaml | .right.a | explode(.)`,
				expected:   []string{"D0, P[0 right a], (!!str)::two\n"},
			})
		})
	}
}

func TestSortKeysSelectorEditsEarlierMap(t *testing.T) {
	const input = `[{extra: {z: 0, a: 0, b: 0}, left: {z: 0, a: 0}, right: {z: 0, a: 0}}, {extra: {z: &n one, a: &k two, b: 0}, left: {a: &x one, z: &x two}, right: {a: *x, z: &x three}}]`
	for _, tt := range []struct{ change, want string }{
		{`parent.extra |= (to_entries | reverse | from_entries)`, "z,two"},
		{`(parent.extra.a | key) = "zz"`, "zz,two"},
	} {
		expression := `.[0] * .[1] | (.extra, .right, .left) |
			sort_keys(select(key != "left"), (select(key == "left") | (` + tt.change + `))) |
			select(key == "left") | parent | to_yaml | from_yaml | [(.extra | keys | .[0]), (.right.a | explode(.))] | join(",")`
		got, err := NewStringEvaluator().Evaluate(expression, input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(got) != tt.want {
			t.Errorf("%s: first edited key and sibling alias resolved to %q, want %q", tt.change, got, tt.want)
		}
	}
}

func TestSortKeysSelectorFollowingAlias(t *testing.T) {
	const input = "base: &base {ready: false}\nleft: &left {ready: true, <<: *base, probe: {ready: true}, z: 1, a: 0}\nright: {probe: *left, z: 2, a: 0}"
	const expression = `(.left, .right) | sort_keys(select(.probe.ready)) | select(key == "left") | parent | .right | keys | .[0]`
	previous := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = previous })
	for _, spec := range []bool{false, true} {
		ConfiguredYamlPreferences.FixMergeAnchorToSpec = spec
		docs, err := readDocuments(strings.NewReader(input), "input.yml", 0, NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		results, err := NewAllAtOnceEvaluator().EvaluateCandidateNodes(expression, docs)
		if err != nil {
			t.Fatal(err)
		}
		if got := results.Front().Value.(*CandidateNode).Value; got != "a" {
			t.Fatalf("merge spec %v: first key of right was %q", spec, got)
		}
	}
}

func TestSortKeysCopiedMergePrecedence(t *testing.T) {
	previous := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = previous })
	for _, tt := range []struct {
		name, base, want, target string
		spec                     bool
	}{
		{"legacy overlapping key", "v: merged", "merged", "source", false},
		{"spec overlapping key", "v: merged", "explicit", "edited", true},
		{"legacy unrelated key", "q: other", "explicit", "edited", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ConfiguredYamlPreferences.FixMergeAnchorToSpec = tt.spec
			input := "base: &base {" + tt.base + "}\nsrc: &x {v: explicit, <<: *base}\nuse: *x"
			docs, err := readDocuments(strings.NewReader(input), "input.yml", 0, NewYamlDecoder(ConfiguredYamlPreferences))
			if err != nil {
				t.Fatal(err)
			}
			expression := `{"0":[.base], "z":[.src], "m":[.use], "a":[.src]} | sort_keys(.z[0]) | sort_keys(.) | to_yaml | from_yaml`
			evaluate := func(probe string) string {
				t.Helper()
				result, err := NewAllAtOnceEvaluator().EvaluateCandidateNodes(expression+" | "+probe, docs)
				if err != nil {
					t.Fatal(err)
				}
				return result.Front().Value.(*CandidateNode).Value
			}
			if got := evaluate(".m[0].v"); got != tt.want {
				t.Fatalf("merged value = %q, want %q", got, tt.want)
			}
			if got := evaluate(`.z[0]="edited" | .a[0]="source" | .m[0] | explode(.)`); got != tt.target {
				t.Fatalf("alias follows %q, want %q", got, tt.target)
			}
		})
	}
}

func TestSortKeysProgrammaticAnchors(t *testing.T) {
	root := &CandidateNode{Kind: MappingNode, Tag: "!!map"}
	for _, entry := range []struct{ key, alias string }{{"a", "b"}, {"c", "d"}} {
		def := createStringScalarNode("same")
		def.Anchor = "x"
		root.AddKeyValueChild(createStringScalarNode(entry.key), def)
		root.AddKeyValueChild(createStringScalarNode(entry.alias), &CandidateNode{Kind: AliasNode, Value: "x", Alias: def})
	}
	result, err := NewAllAtOnceEvaluator().EvaluateNodes(`sort_keys(.) | to_yaml | from_yaml | .a = "updated" | [.b, .d] | explode(.)`, root)
	if err != nil {
		t.Fatal(err)
	}
	values := result.Front().Value.(*CandidateNode).Content
	if len(values) != 2 || values[0].Value != "updated" || values[1].Value != "same" {
		t.Fatalf("unexpected bindings after editing the first definition: %v", values)
	}
}

func TestSortKeysEquivalentCopies(t *testing.T) {
	for _, tt := range []struct{ name, original, replacement string }{
		{"binary integer", "1", "0b1"},
		{"legacy octal integer", "8", "010"},
		{"big integer", "!!int 18446744073709551616", "!!int 0x10000000000000000"},
		{"infinity", ".inf", ".Inf"}, {"NaN", ".nan", ".NaN"},
		{"timestamp", "!!timestamp 2024-01-01T00:00:00Z", "!!timestamp 2023-12-31T19:00:00-05:00"},
		{"precise timestamp", "!!timestamp 2024-01-01T00:00:00.12345678910Z", "!!timestamp 2023-12-31T19:00:00.1234567891-05:00"},
		{"decimal float", "9007199254740992.0", "9.007199254740992e15"},
		{"octal float", "8.0", "!!float 010"},
		{"hex float", "16.0", "!!float 0x10"},
		{"binary", "!!binary YWJj", "!!binary |\n  YW\n  Jj"},
		{"typed mapping keys", "{1: one, '1': two}", "{'1': two, 1: one}"},
		{"reformatted mapping key", "{2: two, 10: ten}", "{0x2: two, 10: ten}"},
		{"sequence mapping keys", "{? [one] : first, ? [two] : second}", "{? [two] : second, ? [one] : first}"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			defs, err := readDocuments(strings.NewReader("src: &x "+tt.original+"\nuse: *x\n"), "input.yml", 0, NewYamlDecoder(ConfiguredYamlPreferences))
			if err != nil {
				t.Fatal(err)
			}
			expression := `{"z": .src, "m": .use, "a": .src} | .z = (` + strconv.Quote(tt.replacement) + ` | from_yaml) | .a = (` + strconv.Quote(tt.original) + ` | from_yaml) | sort_keys(.) | to_yaml | from_yaml | .z = "edited" | .m | explode(.)`
			result, err := NewAllAtOnceEvaluator().EvaluateCandidateNodes(expression, defs)
			if err != nil {
				t.Fatal(err)
			}
			if got := result.Front().Value.(*CandidateNode).Value; got != "edited" {
				t.Fatalf("edited declaration resolves to %q", got)
			}
		})
	}
}

func TestSortKeysCopiedAliasSource(t *testing.T) {
	for _, want := range []string{"first", "second"} {
		t.Run(want, func(t *testing.T) {
			first, second := createStringScalarNode("same"), createStringScalarNode("same")
			first.Anchor, second.Anchor = "x", "x"
			source := first
			if want == "second" {
				source = second
			}
			root := &CandidateNode{Kind: MappingNode, Tag: "!!map"}
			root.AddKeyValueChild(createStringScalarNode("a"), first)
			root.AddKeyValueChild(createStringScalarNode("z"), &CandidateNode{Kind: AliasNode, Value: "x", Alias: source})
			root.AddKeyValueChild(createStringScalarNode("b"), second)
			result, err := NewAllAtOnceEvaluator().EvaluateNodes(`sort_keys(.) | to_yaml | from_yaml | .a="first" | .b="second" | .z | explode(.)`, root)
			if err != nil {
				t.Fatal(err)
			}
			if actual := result.Front().Value.(*CandidateNode).Value; actual != want {
				t.Fatalf("copied alias resolves to %q, want %q", actual, want)
			}
		})
	}
}

func TestSortKeysNewDeclarationInReusedNode(t *testing.T) {
	for _, reuseOriginal := range []bool{false, true} {
		first := createStringScalarNode("same")
		first.Anchor = "x"
		second := first.Copy()
		if reuseOriginal {
			first, second = second, first
		}
		err := second.UnmarshalYAML(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Anchor: "x", Value: "same"}, map[string]*CandidateNode{})
		if err != nil {
			t.Fatal(err)
		}
		root := &CandidateNode{Kind: MappingNode, Tag: "!!map"}
		root.AddKeyValueChild(createStringScalarNode("a"), first)
		root.AddKeyValueChild(createStringScalarNode("z"), &CandidateNode{Kind: AliasNode, Value: "x", Alias: second})
		root.AddKeyValueChild(createStringScalarNode("b"), second)
		result, err := NewAllAtOnceEvaluator().EvaluateNodes(`sort_keys(.) | to_yaml | from_yaml | .a="first" | .b="second" | .z | explode(.)`, root)
		if err != nil {
			t.Fatal(err)
		}
		if got := result.Front().Value.(*CandidateNode).Value; got != "second" {
			t.Fatalf("reuse original %v: new declaration resolves to %q", reuseOriginal, got)
		}
	}
}

func TestSortKeysStreamBindings(t *testing.T) {
	for _, tt := range []struct {
		input, expression, selectValue, want string
	}{
		{"source: &x first\n---\na: *x\nb: &x second\nc: *x\n", "sort_keys(.)", ".a", "first"},
		{"prev: &x first\n---\na: placeholder\nz: &x second\n", `(select(di == 1).a alias = "x") | sort_keys(.)`, ".a", "first"},
		{"tree: {b: {d: &x first}, c: {ref: *x, d: &x second}, a: {d: &x third, ref: *x}}\n---\ntree: {a: 0}\nafter: *x\n",
			"sort_keys(.tree)", ".after", "third"},
	} {
		t.Run(tt.selectValue, func(t *testing.T) {
			run := func(input, expression string) string {
				t.Helper()
				var output bytes.Buffer
				printer := NewSimpleYamlPrinter(bufio.NewWriter(&output), true, 2, true)
				node, err := getExpressionParser().ParseExpression(expression)
				if err != nil {
					t.Fatal(err)
				}
				_, err = NewStreamEvaluator().Evaluate("input.yml", strings.NewReader(input), node, printer, NewYamlDecoder(ConfiguredYamlPreferences))
				if err != nil {
					t.Fatal(err)
				}
				return output.String()
			}
			sorted := run(tt.input, tt.expression)
			got := run(sorted, "select(document_index == 1) | "+tt.selectValue+" | explode(.)")
			if strings.TrimSpace(got) != tt.want {
				t.Fatalf("got %q, want %q after reparsing:\n%s", got, tt.want, sorted)
			}
		})
	}
}

func TestSortKeysFileBindings(t *testing.T) {
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "first.yml"), filepath.Join(dir, "second.yml")}
	for i, input := range []string{"first: &x earlier\n", "a: placeholder\nz: &x local\n"} {
		if err := os.WriteFile(files[i], []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	InitExpressionParser()
	for _, evaluate := range []func(string, []string, Printer, Decoder) error{NewStreamEvaluator().EvaluateFiles, NewAllAtOnceEvaluator().EvaluateFiles} {
		var output bytes.Buffer
		printer := NewSimpleYamlPrinter(bufio.NewWriter(&output), true, 2, true)
		if err := evaluate(`(select(fi == 1).a alias = "x") | sort_keys(.)`, files, printer, NewYamlDecoder(ConfiguredYamlPreferences)); err != nil {
			t.Fatal(err)
		}
		got, err := NewStringEvaluator().Evaluate(`select(di == 1) | .a | explode(.)`, output.String(), NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(got) != "earlier" {
			t.Fatalf("file reference resolves to %q after reparsing", got)
		}
	}
}

func TestSortKeysMergedStreamCopy(t *testing.T) {
	evaluate := func(input, expression string) string {
		t.Helper()
		docs, err := readDocuments(strings.NewReader(input), "input.yml", 0, NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		results, err := NewAllAtOnceEvaluator().EvaluateCandidateNodes(expression, docs)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		printer := NewSimpleYamlPrinter(bufio.NewWriter(&output), true, 2, true)
		if err := printer.PrintResults(results); err != nil {
			t.Fatal(err)
		}
		return output.String()
	}
	input := "a: &x real\nz: *x\n---\nz: placeholder\n"
	merged := "(select(di == 1) * select(di == 0)) | sort_keys(.)"
	if got := evaluate(evaluate(input, merged), ".z | explode(.)"); strings.TrimSpace(got) != "real" {
		t.Fatalf("standalone merge reads %q", got)
	}
	combined := evaluate(input, "(select(di == 0)), ("+merged+")")
	got := evaluate(combined, "(select(di == 0).a = \"edited\") | select(di == 1) | .z | explode(.)")
	if strings.TrimSpace(got) != "real" {
		t.Fatalf("editing the source affected the merged copy: %q", got)
	}

	input = "outer: &x first\n---\nref: *x\nmap: {m: p, a: p, z: p}\nshadow: &x second\n"
	combined = evaluate(input, `select(di==0), (select(di==0).outer as $d | select(di==1) | .map = (.map * {"m": .shadow, "a": .ref, "z": $d}) | sort_keys(.map))`)
	got = evaluate(combined, `(select(di==0).outer="outside") | (select(di==1).map.z="inside") | select(di==1) | .map.a | explode(.)`)
	if strings.TrimSpace(got) != "outside" {
		t.Fatalf("attached map lost a preceding stream reference: %q", got)
	}

	input = "a: placeholder\nz: &x second\n---\nearlier: &x first\n"
	combined = evaluate(input, `select(di == 1), (select(di == 0) | (.a alias = "x") | sort_keys(.))`)
	got = evaluate(combined, `select(di == 1) | .a | explode(.)`)
	if strings.TrimSpace(got) != "first" {
		t.Fatalf("reordering input documents changed the preceding declaration: %q", got)
	}
}

func BenchmarkSortKeysNestedCopiedDefinitions(b *testing.B) {
	for _, depth := range []int{128, 512, 1024} {
		b.Run(strconv.Itoa(depth), func(b *testing.B) {
			var source strings.Builder
			var aliases []string
			source.WriteString("root: ")
			for i := range depth {
				name := "p" + strconv.Itoa(i)
				source.WriteString("&" + name + " {z: ")
				aliases = append(aliases, "*"+name)
			}
			source.WriteString("done" + strings.Repeat(", a: extra}", depth))
			source.WriteString("\nuses: [" + strings.Join(aliases, ", ") + "]\n")
			nodes, err := readDocument(source.String(), "input.yml", 0)
			if err != nil {
				b.Fatal(err)
			}
			evaluator := NewAllAtOnceEvaluator()
			copied, err := evaluator.EvaluateCandidateNodes(". * {}", nodes)
			if err != nil {
				b.Fatal(err)
			}
			nav := NewDataTreeNavigator()
			context := Context{MatchingNodes: copied}
			sort, err := getExpressionParser().ParseExpression("sort_keys(.)")
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if _, err := nav.GetMatchingNodes(context, sort); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkSortKeysPipedSiblings(b *testing.B) {
	for _, tt := range []struct{ selector, row string }{
		{".", "- {z: &x one, a: &x two, m: *x}\n"},
		{"..", "- {z: &x one, a: &x two, m: *x}\n"},
		{".config", "- config: {z: &x one, a: &x two, m: *x}\n"},
	} {
		for _, size := range []int{128, 512} {
			b.Run(tt.selector+"/"+strconv.Itoa(size), func(b *testing.B) {
				nodes, err := readDocument(strings.Repeat(tt.row, size), "input.yml", 0)
				if err != nil {
					b.Fatal(err)
				}
				expression, err := getExpressionParser().ParseExpression(".[] | sort_keys(" + tt.selector + ")")
				if err != nil {
					b.Fatal(err)
				}
				nav := NewDataTreeNavigator()
				context := Context{MatchingNodes: nodes}
				b.ReportAllocs()
				for b.Loop() {
					if _, err := nav.GetMatchingNodes(context, expression); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
