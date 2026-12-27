package yqlib

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		description: "Sort a map containing an alias",
		document:    "{c: &c 0, a: *c, b: 2}",
		expression:  `sort_keys(.)`,
		expected:    []string{"D0, P[], (!!map)::{b: 2, c: &c 0, a: *c}\n"},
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
}

// Reopen the emitted YAML so assertions follow the declaration a reader sees.
func TestSortKeysAnchorBindings(t *testing.T) {
	for _, tt := range []struct{ name, input, sort, probe, want string }{
		{
			"issue 943", "c: &c 0\na: *c\nb: 2",
			`sortKeys(.)`, `.a | explode(.)`, "0",
		},
		{
			"nested maps and sequences", "z: [{k: &v first}]\na: {ref: *v}",
			`sort_keys(..)`, `.a.ref | explode(.)`, "first",
		},
		{
			"renamed alias and declaration", "a: &y one\nb: &x two\nc: *y",
			`(.c alias = "x") | (.a anchor = "x") | sort_keys(.)`, `.c | explode(.)`, "two",
		},
		{
			"equal-valued declarations", "z: &x same\ny: *x\nb: &x same\na: *x",
			`sort_keys(.)`, `.z = "first" | .b = "second" | [(.y | explode(.)), (.a | explode(.))] | join(",")`, "first,second",
		},
		{
			"anchor on a mapping key", "{&k z: one, a: *k}",
			`sort_keys(.)`, `.a | explode(.)`, "z",
		},
		{
			"independent key", "h: &x 0\ne: [*x, &y 11]\nd: [&y 20, &x 21]\nj: &y 52\nb: *y\na: tail",
			`sort_keys(.)`, `[(keys | .[0]), (.b | explode(.)), (.e[0] | explode(.))] | join(",")`, "a,52,0",
		},
		{
			"typed keys with the same spelling", "{z: tail, '1': string, 1: number}",
			`sort_keys(.)`, `to_entries | [.[] | .value] | join(",")`, "string,number,tail",
		},
		{
			"alias following the sorted map", "map: {z: &x first, a: &x second}\nafter: *x",
			`sort_keys(.map)`, `.after | explode(.)`, "second",
		},
		{
			"alphabetical order already preserves every binding", "c: &x first\nd: *x\na: &x second\nb: *x\ne: &x third",
			`sort_keys(.)`, `keys | join(",")`, "a,b,c,d,e",
		},
		{
			"unrelated keys across an empty merge", "z: &base {}\ny: 1\n<<: *base\nb: 2",
			`sort_keys(.)`, `keys | join(",")`, "b,y,z,<<",
		},
		{
			"strict alphabetical order after expanding", "c: &c 0\na: *c\nb: 2",
			`explode(.) | sort_keys(..)`, `keys | join(",")`, "a,b,c",
		},
		{
			"expand each input before overwriting its anchor", "[{z: &x first, a: *x}, {z: other}]",
			`map(explode(.)) | .[0] * .[1] | sort_keys(..)`, `.a`, "first",
		},
		{
			"self-referential value", "z: &tree {self: *tree}\na: *tree",
			`sort_keys(..)`, `.a | alias`, "tree",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			expr := tt.sort + " | to_yaml | from_yaml | " + tt.probe
			got, err := NewStringEvaluator().Evaluate(expr, tt.input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(got) != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSortKeysMergePrecedence(t *testing.T) {
	original := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = original })
	const input = "z: &base {v: base}\nv: explicit\n<<: *base\na: *base"
	const expr = `sort_keys(.) | to_yaml | from_yaml | .v`
	for _, tc := range []struct {
		fixToSpec bool
		want      string
	}{{false, "base"}, {true, "explicit"}} {
		ConfiguredYamlPreferences.FixMergeAnchorToSpec = tc.fixToSpec
		got, err := NewStringEvaluator().Evaluate(expr, input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil || strings.TrimSpace(got) != tc.want {
			t.Fatalf("merge-to-spec %v: got %q, want %q, error %v", tc.fixToSpec, got, tc.want, err)
		}
	}
}

func TestSortKeysRecursiveIsIdempotent(t *testing.T) {
	const input = "{x: &green 1, b: &red 2, a: {z: *red, e: *green}}"
	evaluate := func(source string) string {
		t.Helper()
		sorted, err := NewStringEvaluator().Evaluate("sort_keys(..)", source, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		return sorted
	}
	first := evaluate(input)
	if second := evaluate(first); second != first {
		t.Fatalf("first sort %q, second sort %q", first, second)
	}
}

func TestSortKeysMergedFiles(t *testing.T) {
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "left.yml"), filepath.Join(dir, "right.yml")}
	for i, input := range []string{"z: &x same\ny: *x\n", "b: &x same\na: *x\n"} {
		if err := os.WriteFile(files[i], []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var sorted bytes.Buffer
	printer := NewPrinter(NewYamlEncoder(ConfiguredYamlPreferences), NewSinglePrinterWriter(&sorted))
	err := NewAllAtOnceEvaluator().EvaluateFiles(`select(fi == 0) * select(fi == 1) | sort_keys(..)`, files, printer, NewYamlDecoder(ConfiguredYamlPreferences))
	if err != nil {
		t.Fatal(err)
	}

	const probe = `.z = "left" | .b = "right" | [(.y | explode(.)), (.a | explode(.))] | join(",")`
	got, err := NewStringEvaluator().Evaluate(probe, sorted.String(), NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
	if err != nil || strings.TrimSpace(got) != "left,right" {
		t.Fatalf("reopening merged files got %q, error %v", got, err)
	}
}

func TestSortKeysWithAnEarlierDocument(t *testing.T) {
	const input = "outer: &x first\n---\nmap: {a: *x}\n"
	const expression = `select(di==0), (select(di==0).outer as $d | select(di==1) | .map += {"z": $d} | sort_keys(.map))`
	evaluate := func(expr, stream string) string {
		t.Helper()
		output, err := NewStringEvaluator().EvaluateAll(expr, stream, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		return output
	}
	sorted := evaluate(expression, input)
	got := evaluate(`(select(di==0).outer="outside") | (select(di==1).map.z="inside") | select(di==1) | .map.a | explode(.)`, sorted)
	if strings.TrimSpace(got) != "outside" {
		t.Fatalf("alias in second document resolved to %q", got)
	}
}

func TestSortKeysOperatorScenarios(t *testing.T) {
	for _, tt := range sortKeysOperatorScenarios {
		testScenario(t, &tt)
	}
	documentOperatorScenarios(t, "sort-keys", sortKeysOperatorScenarios)
}
