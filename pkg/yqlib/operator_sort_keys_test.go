package yqlib

import (
	"bytes"
	"container/list"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
		description:    "Sort keys recursively",
		subdescription: "Note the array elements are left unsorted, but maps inside arrays are sorted",
		document:       `{bParent: {c: dog, array: [3,1,2]}, aParent: {z: donkey, x: [{c: yum, b: delish}, {b: ew, a: apple}]}}`,
		expression:     `sort_keys(..)`,
		expected: []string{
			"D0, P[], (!!map)::{aParent: {x: [{b: delish, c: yum}, {a: apple, b: ew}], z: donkey}, bParent: {array: [3, 1, 2], c: dog}}\n",
		},
	},
}

func evaluateSortExpression(expression, input string) (string, error) {
	return ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewStringEvaluator().Evaluate(expression, input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
}

// Reopen the emitted YAML so assertions follow the declaration a reader sees.
func TestSortKeysAnchorBindings(t *testing.T) {
	const renamedMerge = "z: &empty {}\ny: &full {k: supplied}\nk: explicit\n<<: *full\nb: 2"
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
			"renamed alias while reordering", "a: &y one\nz: &x two\nc: *y",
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
			"typed keys with the same spelling during fallback", "z: &v anchor\n'1': *v\n1: free",
			`sort_keys(.)`, `to_entries | [.[] | [(.key | tag), .key] | join(":")] | join(",")`, "!!str:z,!!str:1,!!int:1",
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
			"assigned merge alias to a local empty map", "z: &base {}\ny: 1\n<<: null\nb: 2",
			`(.["<<"] alias = "base") | sort_keys(.)`, `keys | join(",")`, "b,y,z,<<",
		},
		{
			"assigned alias in a single-source merge sequence", "z: &base {}\ny: 1\n<<: [null]\nb: 2",
			`(.["<<"][0] alias = "base") | sort_keys(.)`, `keys | join(",")`, "b,y,z,<<",
		},
		{
			"assigned merge alias to a local nonempty map", "z: &base {v: 1}\ny: 1\n<<: null\nb: 2",
			`(.["<<"] alias = "base") | sort_keys(.)`, `keys | join(",")`, "z,y,<<,b",
		},
		{
			"assigned merge alias resolves outside the selected map",
			"empty: &e {}\nfull: &n {k: inherited}\nm: {k: explicit, <<: *e, z: last}",
			`(.m["<<"] alias = "n") | sort_keys(.m)`, `.m.k`, "inherited",
		},
		{
			"external merge source alongside local bindings",
			"empty: &e {}\nfull: &n {k: inherited}\nm: {k: explicit, <<: *e, z: &mark last, a: *mark}",
			`(.m["<<"] alias = "n") | sort_keys(.m)`, `.m.k`, "inherited",
		},
		{
			"renamed merge alias with a nonempty in-memory target", renamedMerge,
			`(.["<<"] alias = "empty") | sort_keys(.) | [(keys | join(",")), .k]`,
			`join("/")`, "z,y,k,<<,b/supplied",
		},
		{
			"renamed merge alias reopened before sorting", renamedMerge,
			`(.["<<"] alias = "empty") | to_yaml | from_yaml | sort_keys(.) | [(keys | join(",")), .k]`,
			`join("/")`, "b,k,y,z,<</explicit",
		},
		{
			"alias key in a merge source", "hold: &k v\nb: &s {*k : fromBase}\nv: explicit\n<<: *s\na: *s",
			`sort_keys(.)`, `explode(.) | .v`, "fromBase",
		},
		{
			"alias key beside a merge", "hold: &k v\nb: &s {v: fromBase}\n*k : explicit\n<<: *s\na: *s",
			`sort_keys(.)`, `explode(.) | .v`, "fromBase",
		},
		{
			"quoted legacy merge before an override", "outside: &s {v: outside}\nm: {z: &s {v: fromBase}, '<<': *s, v: explicit, a: *s}",
			`sort_keys(.m)`, `.m | explode(.) | .v`, "explicit",
		},
		{
			"typed alias key in a separately sorted legacy merge source",
			"hold: &k '1'\ns: &s {*k : text, 1: integer}\nm: {<<: *s}",
			`sort_keys(.s)`, `.m | explode(.) | to_entries | [.[] | [(.key | tag), .value] | join(":")] | join(",")`,
			"!!str:integer",
		},
		{
			"typed alias key alongside a legacy empty merge",
			"hold: &k 1\nm: {*k : numeric, '1': text, <<: []}",
			`sort_keys(.m)`, `.m | explode(.) | to_entries | [.[] | [(.key | tag), .value] | join(":")] | join(",")`,
			"!!int:text",
		},
		{
			"legacy multi-source merge with a matching scalar value",
			"word: &word blue\nempty: &empty {}\nsource: &source {blue: projected}\ndata: {z: *word, b: &x first, a: &x last, <<: [*empty, *source]}",
			`sort_keys(.data)`, `.data | explode(.) | .blue`, "projected",
		},
		{
			"opaque legacy merge keeps its original positions",
			"base: &defaults {v: 1}\nconfig: {z: &x hi, <<: *defaults, b: 2, a: *x}",
			`sort_keys(.config)`, `.config | keys | join(",")`, "z,<<,b,a",
		},
		{
			"legacy merge keeps the whole map when its source supplies keys",
			"{z: &base {v: from_base}, y: 1, <<: *base, b: 2}",
			`sort_keys(.)`, `keys | join(",")`, "z,y,<<,b",
		},
		{
			"one map selected through three aliases",
			"bundle: &bundle {settings: {z: &v 1, a: *v, b: 2}}\nrefs: [*bundle, *bundle, *bundle]",
			`[.refs[].settings | sort_keys(.) | keys | join(",")]`, `join("/")`, "b,z,a/b,z,a/b,z,a",
		},
		{
			"bracket target selected through three aliases",
			"bundle: &bundle {settings: {z: &v 1, a: *v, b: 2}}\nrefs: [*bundle, *bundle, *bundle]",
			`[.refs[] | sort_keys(.["settings"]) | .settings | keys | join(",")]`, `join("/")`, "b,z,a/b,z,a/b,z,a",
		},
		{
			"declaration positions in separately selected maps",
			"first: {z: [&v one, &p 1, &q 2], a: *v}\nsecond: {z: [&v two, &r 3, &s 4], a: *v}",
			`sort_keys((.first, .second))`, `[(.first.a | explode(.)), (.second.a | explode(.))] | join(",")`, "one,two",
		},
		{
			"selected child within a map retained for its alias key",
			"hint: &k name\ndata: {z: {z: &v 1, a: *v, b: 2}, *k : explicit, a: *k}",
			`sort_keys(..)`, `.data.z | keys | join(",")`, "b,z,a",
		},
		{
			"selector adds an alias between sorts of the same map",
			"cfg: {z: &x before, b: *x}\nref: *x\nticks: [u, a]",
			`.ticks[] | sort_keys(. as $key | parent | parent | .cfg[$key] = .ref | .cfg) | select(. == "a") | parent | parent`,
			`.cfg.a | explode(.)`, "before",
		},
		{
			"sorting before a lookup converts a tagged map to a sequence",
			"one: {y: [skip, &m {z: {z: 1, a: 2}, a: {z: 3, a: 4}}]}\ntwo: {y: *m}",
			`(.one.y[1] tag = "!!null") | (.one, .two) | sort_keys(.y[1]) | select(key == "one") | .y[1][1]`,
			`keys | join(",")`, "a,z",
		},
		{
			"later selector observes the previous sort",
			"l: {z: &x 1, a: *x, b: free}\nr: {zz: 1, aa: 2}",
			`(.l, .r) | sort_keys(select((key == "l") or ((parent.l | keys | .[0]) == "b"))) | select(key=="r") | parent`, `.r | keys | .[0]`, "aa",
		},
		{
			"single-source merge sequence", "z: &base {}\ny: 1\n<<: [*base]\nb: 2",
			`sort_keys(.)`, `keys | join(",")`, "b,y,z,<<",
		},
		{
			"empty merge sequence", "{z: &bind 1, <<: [], a: *bind}",
			`sort_keys(.)`, `keys | join(",")`, "<<,z,a",
		},
		{
			"two empty legacy merge sources", "z: &first {}\ny: &second {}\n<<: [*first, *second]\na: 1",
			`sort_keys(.)`, `keys | join(",")`, "z,y,<<,a",
		},
		{
			"precedence across multiple physical merges", "{z: &one {v: first}, y: &two {v: second}, <<: *one, v: explicit, <<: *two, a: *one}",
			`sort_keys(.)`, `.v`, "second",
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
			"expand each input before displacing its anchor", "[{z: old, a: old}, {a: &cfg 42, z: *cfg}]",
			`map(explode(.)) | .[0] * .[1] | sort_keys(..)`, `.z`, "42",
		},
		{
			"expand before a merge shadows an alias target", "[{a: &cfg 7, z: placeholder, m: placeholder}, {m: &cfg 42, z: *cfg}]",
			`map(explode(.)) | .[0] * .[1] | sort_keys(..)`, `.z`, "42",
		},
		{
			"preserve redeclaration order on fallback", "{d: &x first, b: &x second, c: &x last, a: *x}",
			`sort_keys(.)`, `keys | join(",")`, "d,b,c,a",
		},
		{
			"self-referential value", "z: &tree {self: *tree}\na: *tree",
			`sort_keys(..)`, `.a | alias`, "tree",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			expr := tt.sort + " | to_yaml | from_yaml | " + tt.probe
			got, err := evaluateSortExpression(expr, tt.input)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(got) != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSortKeysRoundTripWithConfiguredDecoder(t *testing.T) {
	evaluator := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewStringEvaluator()
	encoder := NewYamlEncoder(ConfiguredYamlPreferences)
	sorted, err := evaluator.Evaluate("sortKeys(.)", "c: &c 0\na: *c\nb: 2", encoder, testingDecoder)
	if err != nil {
		t.Fatal(err)
	}
	got, err := evaluator.Evaluate(".a | explode(.)", sorted, encoder, testingDecoder)
	if err != nil || strings.TrimSpace(got) != "0" {
		t.Fatalf("reader resolved the alias to %q, want 0, error %v", got, err)
	}
}

func TestSortKeysBatchKeepsDistinctMaps(t *testing.T) {
	first, second := &CandidateNode{Kind: MappingNode}, &CandidateNode{Kind: MappingNode}
	scalar := createStringScalarNode("unused")
	var input list.List
	var batch sortMapBatch
	input.PushBack(scalar)
	batch.add(&input)
	if len(batch.maps) != 0 || batch.selected != nil {
		t.Fatal("scalar results created a pending sort")
	}
	input.PushBack(first)
	input.PushBack(first)
	input.PushBack(second)
	batch.add(&input)
	batch.add(&input)
	if len(batch.maps) != 2 || batch.maps[0] != first || batch.maps[1] != second {
		t.Fatalf("expected both maps once in encounter order, got %v", batch.maps)
	}
	batch.sort(true)
	batch.add(&input)
	if len(batch.maps) != 0 {
		t.Fatal("a second selection scheduled an already sorted map")
	}
	batch.invalidate()
	batch.add(&input)
	if len(batch.maps) != 2 {
		t.Fatal("maps were skipped after a mutation")
	}
	batch.sort(false)
	if len(batch.maps) != 0 || batch.selected != nil || batch.completed != nil || batch.cache.spans != nil {
		t.Fatal("finished batch retained maps")
	}
}

func TestSortKeysUsesExistingTargetsAcrossInputs(t *testing.T) {
	for _, tc := range []struct {
		selector string
		reuse    bool
	}{
		{`keys[]`, false},
		{`keys[] | .nested`, false},
		{`(keys[], .settings)`, false},
		{`select(keys[]) | .settings`, true},
		{`keys[] | $settings`, true},
	} {
		expr, err := getExpressionParser().ParseExpression(tc.selector)
		if err != nil {
			t.Fatal(err)
		}
		if got := canReuseKeySorts(expr); got != tc.reuse {
			t.Errorf("%s: got cache reuse %v, want %v", tc.selector, got, tc.reuse)
		}
	}
}

func TestSortKeysIndexGrowthStaysWithinBudget(t *testing.T) {
	source := "tree: {m: {x: 1}, z: 2}\noutside: [" + strings.Repeat("v, ", 8192) + "]"
	nodes, err := ReadDocuments(strings.NewReader(source), NewYamlDecoder(ConfiguredYamlPreferences))
	if err != nil {
		t.Fatal(err)
	}
	root := nodes.Front().Value.(*CandidateNode)
	tree := root.Content[1]
	child := tree.Content[1]
	if enclosingSortRoot(child, 3) != child || enclosingSortRoot(child, 4) != tree || enclosingSortRoot(child, 32) != tree {
		t.Fatal("index growth exceeded the budget or missed a fitting ancestor")
	}
	detached := &CandidateNode{Kind: MappingNode, Parent: tree}
	if enclosingSortRoot(detached, 32) != detached {
		t.Fatal("index growth followed a former parent")
	}
}

func TestSortKeysRemembersAnchorFreeSubtreesUntilMutation(t *testing.T) {
	docs, err := ReadDocuments(strings.NewReader("{z: [plain], marker: &a value, tail: [one, two]}"), NewYamlDecoder(ConfiguredYamlPreferences))
	if err != nil {
		t.Fatal(err)
	}
	plain := docs.Front().Value.(*CandidateNode).Content[1]
	var batch sortMapBatch
	batch.add(docs)
	batch.sort(true)
	if hasAnchors, found := batch.cache.anchorPresence[plain]; !found || hasAnchors {
		t.Fatal("the read discarded the known anchor-free subtree")
	}
	batch.invalidate()
	if batch.cache.anchorPresence != nil {
		t.Fatal("a mutation retained stale anchor information")
	}
}

func TestSortKeysTraversalInvalidatesCache(t *testing.T) {
	for _, tc := range []struct {
		input, path string
		mutates     bool
	}{
		{"null", `.["absent"]`, true},
		{"[1]", ".[3]", true},
		{"[1]", ".[0]", false},
	} {
		nodes, err := ReadDocuments(strings.NewReader(tc.input), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		expr, err := getExpressionParser().ParseExpression(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		sorted := &CandidateNode{Kind: MappingNode}
		batch := sortMapBatch{completed: map[*CandidateNode]bool{sorted: true}}
		context := newEvaluationContext(nodes)
		context.activeKeySort = &batch
		child := context.SingleReadonlyChildContext(nodes.Front().Value.(*CandidateNode))
		if _, err := NewDataTreeNavigator().GetMatchingNodes(child, expr); err != nil {
			t.Fatal(err)
		}
		if batch.completed[sorted] == tc.mutates {
			t.Fatalf("traversing %s on %s: cache retained %v", tc.path, tc.input, batch.completed[sorted])
		}
	}
}

func TestSortKeysModes(t *testing.T) {
	for _, tc := range []struct{ name, input, expression, preserved, alphabetical string }{
		{
			"alphabetical keys", "c: &c 0\na: *c\nb: 2", `sort_keys(.) | keys | join(",")`, "b,c,a", "a,b,c",
		},
		{
			"physical pairs with equal spelling", "{z: tail, '1': string, 1: number}",
			`sort_keys(.) | to_entries | [.[] | .value] | join(",")`, "string,number,tail", "number,number,tail",
		},
		{
			"legacy inline merge without aliases", "{z: 1, v: explicit, <<: {v: merged}}",
			`sort_keys(.) | to_yaml | from_yaml | .v`, "merged", "explicit",
		},
		{
			"merge shadows a declaration", "[{a: &cfg 7, z: old, m: old}, {m: &cfg 42, z: *cfg}]",
			`.[0] * .[1] | sort_keys(..) | to_yaml | from_yaml | .z | explode(.)`, "7", "42",
		},
		{
			"merge moves a declaration", "[{z: old, a: old}, {a: &cfg 42, z: *cfg}]",
			`.[0] * .[1] | sort_keys(..) | to_yaml | from_yaml | .z | explode(.)`, "", "42",
		},
		{
			"in-place alias identity", "{z: &cfg before, a: *cfg}",
			`sort_keys(.) | .z = "after" | .a | explode(.)`, "after", "after",
		},
		{
			"single-file legacy merge precedence", "config: {z: &x first, a: &x second, v: explicit, <<: {v: merged}}",
			`sort_keys(..) | to_yaml | from_yaml | .config.v`, "merged", "explicit",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, preserve := range []bool{false, true} {
				prefs := EvaluationPreferences{}
				if preserve {
					prefs = ConfiguredYamlPreferences.WithAnchorPreservingKeySort()
				}
				got, err := prefs.NewStringEvaluator().Evaluate(tc.expression, tc.input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
				want := tc.alphabetical
				if preserve {
					want = tc.preserved
				}
				if want == "" {
					if err == nil || !strings.Contains(err.Error(), "unknown anchor") {
						t.Fatalf("expected an unresolved forward reference, got %q, error %v", got, err)
					}
				} else if err != nil || strings.TrimSpace(got) != want {
					t.Fatalf("preserve %v: got %q, want %q, error %v", preserve, got, want, err)
				}
			}
		})
	}
}

func TestSortKeysEvaluatorPreferences(t *testing.T) {
	anchored := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewStringEvaluator()
	alphabetical := NewStringEvaluator()

	const expr = `sort_keys(.) | keys | join(",")`
	const input = "c: &c 0\na: *c\nb: 2"
	for _, tc := range []struct {
		eval StringEvaluator
		want string
	}{{anchored, "b,c,a"}, {alphabetical, "a,b,c"}} {
		for _, run := range []func(string, string, Encoder, Decoder) (string, error){tc.eval.Evaluate, tc.eval.EvaluateAll} {
			result, err := run(expr, input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
			if err != nil || strings.TrimSpace(result) != tc.want {
				t.Fatalf("got %q, %v; want %q", result, err, tc.want)
			}
		}
	}
}

func TestSortKeysBeforeLiteralMergeLookup(t *testing.T) {
	const source = "base: &b {x: merged}\nleft: {x: explicit, <<: *b, z: 1}\nright: {z: 1, a: 2}"
	const expr = `(.left, .right) | sort_keys(select(key == "left" or parent.left.x == "explicit")) | select(key == "right") | keys | join(",")`
	original := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = original })
	for _, traversalSpec := range []bool{false, true} {
		ConfiguredYamlPreferences.FixMergeAnchorToSpec = traversalSpec
		for _, sortSpec := range []bool{false, true} {
			yaml := NewDefaultYamlPreferences()
			yaml.FixMergeAnchorToSpec = sortSpec
			evaluator := yaml.WithAnchorPreservingKeySort().NewStringEvaluator()
			result, err := evaluator.Evaluate(expr, source, NewYamlEncoder(yaml), NewYamlDecoder(yaml))
			want := "z,a"
			if traversalSpec || sortSpec {
				want = "a,z"
			}
			if err != nil || strings.TrimSpace(result) != want {
				t.Fatalf("traversal spec %v, sort spec %v: got %q, %v; want %q", traversalSpec, sortSpec, result, err, want)
			}
		}
	}
}

func TestSortKeysStreamInFreshProcess(t *testing.T) {
	const child = "YQ_TEST_SORT_STREAM"
	entryPoint := os.Getenv(child)
	if entryPoint == "" {
		testBinary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{"EvaluateFiles", "EvaluateNew"} {
			command := exec.Command(testBinary, "-test.run=^TestSortKeysStreamInFreshProcess$")
			command.Env = append(os.Environ(), child+"="+method)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("%s in fresh Go process: %v\n%s", method, err, output)
			}
		}
		return
	}

	var out bytes.Buffer
	prefs := NewDefaultYamlPreferences()
	evaluator := prefs.WithAnchorPreservingKeySort().NewStreamEvaluator()
	printer := NewPrinter(NewYamlEncoder(prefs), NewSinglePrinterWriter(&out))
	const input = "{c: &c 0, a: *c, b: 2}"
	const sort = `sort_keys(.) | keys | join(",")`
	var err error
	switch entryPoint {
	case "EvaluateFiles":
		file := filepath.Join(t.TempDir(), "anchors.yml")
		if err := os.WriteFile(file, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		err = evaluator.EvaluateFiles(sort, []string{file}, printer, NewYamlDecoder(prefs))
	case "EvaluateNew":
		err = evaluator.EvaluateNew(strconv.Quote(input)+" | from_yaml | "+sort, printer)
	default:
		t.Fatalf("unknown streaming entry point %q", entryPoint)
	}
	if err != nil || strings.TrimSpace(out.String()) != "b,c,a" {
		t.Fatalf("got %q, %v", out.String(), err)
	}
}

func TestSortKeysAppliesEarlierMatchesOnError(t *testing.T) {
	for _, selector := range []string{`.y.y`, `.y["y"]`} {
		docs, err := ReadDocuments(strings.NewReader("y: {y: {c: &x 0, a: *x, b: 2}}\n---\ny: [1]"), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		root := docs.Front().Value.(*CandidateNode)
		expr, err := getExpressionParser().ParseExpression("sort_keys(" + selector + ")")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewDataTreeNavigator().GetMatchingNodes(Context{MatchingNodes: docs}, expr); err == nil {
			t.Fatal("expected the field lookup on the second document to fail")
		}
		if first := root.Content[1].Content[1].Content[0].Value; first != "b" {
			t.Fatalf("%s: first document starts with %q, want b", selector, first)
		}
	}
}

func TestSortKeysChainedFieldPaths(t *testing.T) {
	for _, tc := range []struct{ path, input, want string }{
		{`.y["y"]`, "y: {y: {z: &v 1, a: *v, b: 2}}\n---\ny: null",
			"y: {y: {b: 2, z: &v 1, a: *v}}\n---\ny: {}"},
		{`.["y"]["2"]`, "y: {\"2\": {z: &v 1, a: *v, b: 2}}\n---\ny: []",
			"y: {\"2\": {b: 2, z: &v 1, a: *v}}\n---\ny:\n  - null\n  - null\n  - null"},
	} {
		got, err := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewStringEvaluator().EvaluateAll("sort_keys("+tc.path+")", tc.input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil || strings.TrimSpace(got) != tc.want {
			t.Fatalf("%s: got %q, want %q, error %v", tc.path, got, tc.want, err)
		}
	}
}

func TestSortKeysBeforeComparisonCopiesAKey(t *testing.T) {
	for _, tc := range []struct{ key, read string }{
		{"{z: first, a: second}", "key"},
		{"{inner: {z: first, a: second}}", "key | .inner"},
		{"[{z: first, a: second}]", "key | .[0]"},
	} {
		input := "? " + tc.key + "\n: 1\nye: 2\na: 3"
		expr := `((.[""] | ` + tc.read + `), .) | sort_keys(select(has("z") or has((.[""] > 0) | ` + tc.read + ` | .[] | key))) | select(has("ye")) | keys | .[-2:] | join(",")`
		got, err := evaluateSortExpression(expr, input)
		if err != nil || strings.TrimSpace(got) != "a,ye" {
			t.Fatalf("%s: got %q, want a,ye, error %v", tc.read, got, err)
		}
	}
}

func TestSortKeysRegexArguments(t *testing.T) {
	const input = "target: {z: &v on, a: *v, m: 0}\nrows: [{name: cfg, extra: d}, {name: cfg, extra: b}]"
	const addKey = `parent.extra as $field | ($t[$field] = 0)`
	for _, tc := range []struct {
		args, keys string
		reuse      bool
	}{
		{`"^cfg$"; ""`, "m,z,a", true},
		{`"^cfg$"; "g"`, "m,z,a", true},
		{`"^cfg$"; (` + addKey + ` | "g")`, "b,d,m,z,a", false},
		{`(` + addKey + ` | "^cfg$"); "g"`, "b,d,m,z,a", false},
	} {
		selector := `select(.name | test(` + tc.args + `)) | $t`
		expr, err := getExpressionParser().ParseExpression(selector)
		if err != nil {
			t.Fatal(err)
		}
		if canReuseKeySorts(expr) != tc.reuse {
			t.Fatalf("test(%s): expected key sort reuse %v", tc.args, tc.reuse)
		}
		got, err := evaluateSortExpression(`.target ref $t | .rows[] | sort_keys(`+selector+`) | select(.extra == "b") | $t | keys | join(",")`, input)
		if err != nil || strings.TrimSpace(got) != tc.keys {
			t.Fatalf("test(%s): got %q, want %q, error %v", tc.args, got, tc.keys, err)
		}
	}
}

func TestSortKeysWithALiveLibraryValue(t *testing.T) {
	for _, readKey := range []bool{false, true} {
		docs, err := ReadDocuments(strings.NewReader("z: first\na: second\n---\nc: 1\na: 2"), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		first := docs.Front().Value.(*CandidateNode)
		literal := first
		probe := "0 | .[] | key"
		if readKey {
			literal = createStringScalarNode("value")
			literal.Key = first
			probe = "0 | key | .[] | key"
		}
		expr, err := getExpressionParser().ParseExpression("sort_keys(select(has(" + probe + ")))")
		if err != nil {
			t.Fatal(err)
		}
		// Bind the only literal to a live node, as callers of the Go API can do.
		var bind func(*ExpressionNode)
		bind = func(n *ExpressionNode) {
			if n == nil {
				return
			}
			if n.Operation.OperationType == valueOpType {
				n.Operation = &Operation{OperationType: valueOpType, CandidateNode: literal}
			}
			bind(n.LHS)
			bind(n.RHS)
		}
		bind(expr)
		if _, err := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewDataTreeNavigator().GetMatchingNodes(Context{MatchingNodes: docs}, expr); err != nil {
			t.Fatal(err)
		}
		if got := docs.Back().Value.(*CandidateNode).Content[0].Value; got != "a" {
			t.Fatalf("%s: second map starts with %q, want a", probe, got)
		}
	}
}

func TestSortKeysBeforeMapIteration(t *testing.T) {
	for _, receiver := range []string{"*shared", "{<<: *shared}"} {
		input := "left: &shared {z: &x first, a: *x, b: 2}\nright: {order: " + receiver + ", b: true, a: true}"
		for _, lookup := range []string{`.order[]`, `.order["*"]`} {
			expr := `(.left, .right) | sort_keys(select(has("z") or has(` + lookup + ` | key))) | select(key == "right") | keys | join(",")`
			got, err := evaluateSortExpression(expr, input)
			if err != nil || strings.TrimSpace(got) != "a,b,order" {
				t.Fatalf("%s on %s: got %q, want a,b,order, error %v", lookup, receiver, got, err)
			}
		}
	}
}

func TestSortKeysBeforeAndAfterArrayPadding(t *testing.T) {
	previous := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	ConfiguredYamlPreferences.FixMergeAnchorToSpec = false
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = previous })
	const input = "one: {y: {\"2\": {z: &v start, <<: &seq [], b: 1, a: *v}}}\ntwo: {y: *seq}"
	for _, tc := range []struct{ inputs, want string }{
		{"(.one, .two)", "<<,b,z,a"},
		{"(.two, .one)", "z,<<,b,a"},
	} {
		// Index 2 reached through the alias can pad the other map's merge source.
		for _, path := range []string{`.y[2]`, `.y["2"]`, `select(has("y")) | .y[2]`, `select(has("y")) | .y["2"]`, `.y | select(true) | .["2"]`, `select((.y // false) and length > 0) | .y[2]`} {
			expr := tc.inputs + " | sort_keys(" + path + `) | select(key == "one") | .y["2"] | keys | join(",")`
			got, err := evaluateSortExpression(expr, input)
			if err != nil || strings.TrimSpace(got) != tc.want {
				t.Fatalf("%s: got %q, want %q, error %v", expr, got, tc.want, err)
			}
		}
	}
}

func TestSortKeysExpandBeforeMerge(t *testing.T) {
	original := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = original })
	ConfiguredYamlPreferences.FixMergeAnchorToSpec = true
	for _, tc := range []struct{ input, probe, want string }{
		{
			`[{holder: &x 1, '<<': keep, data: {one: *x, <<: {foo: bar}}}, {other: 2}]`,
			`[.["<<"], .data.foo, .data.one] | join(",")`, "keep,bar,1",
		},
		{
			`[{base: &v 42, <<: &cfg {nested: *v}, ref: *cfg}, {other: 1}]`,
			`.ref.nested`, "42",
		},
	} {
		expr := `map(explode(..)) | .[0] * .[1] | sort_keys(..) | to_yaml | from_yaml | ` + tc.probe
		got, err := evaluateSortExpression(expr, tc.input)
		if err != nil || strings.TrimSpace(got) != tc.want {
			t.Fatalf("reopened expanded inputs got %q, want %q, error %v", got, tc.want, err)
		}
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
		got, err := evaluateSortExpression(expr, input)
		if err != nil || strings.TrimSpace(got) != tc.want {
			t.Fatalf("merge-to-spec %v: got %q, want %q, error %v", tc.fixToSpec, got, tc.want, err)
		}
	}
}

func TestSortKeysAliasKeyOverridesMerge(t *testing.T) {
	previous := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	ConfiguredYamlPreferences.FixMergeAnchorToSpec = true
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = previous })
	for _, tc := range []struct{ input, expr, want string }{
		{"hint: &k real\ns: &s {real: inherited}\ndata: {*k : explicit, <<: *s}",
			`sort_keys(.data) | to_yaml | from_yaml | .data | explode(.) | to_entries | map(.value) | join(",")`, "explicit"},
		{"hint: &k real\nsource: &s {*k : inherited}\nrecv: {z: {<<: *s}, a: {<<: *s, k: override}}",
			`sort_keys(.recv) | to_yaml | from_yaml | .recv | explode(.) | [.z.real, .a.real, .a.k] | join(",")`, "inherited,inherited,override"},
	} {
		got, err := evaluateSortExpression(tc.expr, tc.input)
		if err != nil || strings.TrimSpace(got) != tc.want {
			t.Fatalf("expanded merge got %q, want %q, error %v", got, tc.want, err)
		}
	}
}

func TestSortKeysTaggedMergeOrder(t *testing.T) {
	previous := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = previous })
	for _, input := range []struct{ yaml, prepare string }{
		{"s1: &a {v: first}\ns2: &b {v: second}\ndata: {!!merge z: *a, <<: *b}", "."},
		{"s1: &p {v: first}\ns2: &q {v: second}\ndata: {z: *p, a: *q}",
			`((.data.z | key) tag = "tag:yaml.org,2002:merge") | ((.data.a | key) tag = "tag:yaml.org,2002:merge")`},
	} {
		for _, tc := range []struct {
			spec bool
			want string
		}{{false, "second"}, {true, "first"}} {
			ConfiguredYamlPreferences.FixMergeAnchorToSpec = tc.spec
			for _, query := range []string{".data.v", ".data | explode(.) | .v"} {
				expr := input.prepare + " | sort_keys(.data) | to_yaml | from_yaml | " + query
				got, err := evaluateSortExpression(expr, input.yaml)
				if err != nil || strings.TrimSpace(got) != tc.want {
					t.Fatalf("spec %v, %s: got %q, want %q, error %v", tc.spec, expr, got, tc.want, err)
				}
			}
		}
	}
}

func TestSortKeysRecursiveIsIdempotent(t *testing.T) {
	const input = "{x: &green 1, b: &red 2, a: {z: *red, e: *green}}"
	evaluate := func(source string) string {
		t.Helper()
		sorted, err := evaluateSortExpression("sort_keys(..)", source)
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
	err := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewAllAtOnceEvaluator().EvaluateFiles(`select(fi == 0) * select(fi == 1) | sort_keys(..)`, files, printer, NewYamlDecoder(ConfiguredYamlPreferences))
	if err != nil {
		t.Fatal(err)
	}

	const probe = `.z = "left" | .b = "right" | [(.y | explode(.)), (.a | explode(.))] | join(",")`
	got, err := evaluateSortExpression(probe, sorted.String())
	if err != nil || strings.TrimSpace(got) != "left,right" {
		t.Fatalf("reopening merged files got %q, error %v", got, err)
	}
}

func TestSortKeysWithAnEarlierDocument(t *testing.T) {
	const input = "outer: &x first\n---\nmap: {z: *x, m: 0}\n"
	const expression = `select(di==0), (select(di==0).outer as $d | select(di==1) | .map += {"a": $d} | sort_keys(.map))`
	evaluate := func(expr, stream string) string {
		t.Helper()
		output, err := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewStringEvaluator().EvaluateAll(expr, stream, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil {
			t.Fatal(err)
		}
		return output
	}
	sorted := evaluate(expression, input)
	got := evaluate(`(select(di==0).outer="outside") | (select(di==1).map.a="inside") | select(di==1) | .map.z | explode(.)`, sorted)
	if strings.TrimSpace(got) != "outside" {
		t.Fatalf("alias in second document resolved to %q", got)
	}
}

func BenchmarkSortKeysRecursiveAnchors(b *testing.B) {
	for _, depth := range []int{64, 128, 256, 512} {
		b.Run(strconv.Itoa(depth), func(b *testing.B) {
			var source strings.Builder
			for i := range depth {
				name := "v" + strconv.Itoa(i)
				source.WriteString("{z: &" + name + " value, a: *" + name + ", y: ")
			}
			source.WriteString("{}" + strings.Repeat("}", depth))
			input := source.String()
			for _, tc := range []struct{ name, expression string }{
				{"recursive", `sort_keys(..)`},
				{"piped", `.. | select(kind == "map") | sort_keys(.) | keys`},
				{"path", `.. | select(kind == "map") | sort_keys(.y) | keys`},
				{"observed-children", `.. | select(kind == "map") | sort_keys(.[]) | select(false)`},
				{"parent", `.. | select(kind == "map") | sort_keys(parent) | keys`},
				{"bracket", `.. | select(kind == "map") | sort_keys(.["y"]) | keys`},
				{"mixed-path", `.. | select(kind == "map") | sort_keys(.y["y"]) | keys`},
				{"bracket-path", `.. | select(kind == "map") | sort_keys(.["y"]["y"]) | keys`},
				{"filtered-bracket", `.. | select(kind == "map") | sort_keys(select(has("y")) | .["y"]) | keys`},
				{"predicate", `.. | select(kind == "map") | sort_keys(select(kind != "seq" and has("z"))) | keys`},
				{"filtered", `.. | select(kind == "map") | sort_keys(select(kind == "map")) | keys`},
			} {
				b.Run(tc.name, func(b *testing.B) { benchmarkRecursiveKeySort(b, input, tc.expression) })
			}
			b.Run("mixed-path-null-leaf", func(b *testing.B) {
				withNull := strings.Replace(input, "{}", "{y: null}", 1)
				benchmarkRecursiveKeySort(b, withNull, `.. | select(kind == "map") | sort_keys(.y["y"]) | keys`)
			})
			b.Run("disjoint-map-iteration", func(b *testing.B) {
				withFlags := strings.ReplaceAll(input, ", y: ", ", flags: {z: true, a: true}, y: ")
				benchmarkRecursiveKeySort(b, withFlags, `.. | select(has("flags")) | sort_keys(select(.flags[])) | select(false)`)
			})
		})
	}
}

func BenchmarkSortKeysArrayIndex(b *testing.B) {
	for _, depth := range []int{64, 256, 512} {
		input := strings.Repeat("{z: &v 1, a: *v, items: [", depth) + "{}" + strings.Repeat("]}", depth)
		for _, target := range []string{".items[0]", ".items[]", "(.items[0], .items[0])"} {
			b.Run(strconv.Itoa(depth)+"/"+target, func(b *testing.B) {
				benchmarkRecursiveKeySort(b, input, `.. | select(kind == "map") | sort_keys(`+target+`) | select(false)`)
			})
		}
	}
}

func BenchmarkSortKeysChildFirstReads(b *testing.B) {
	for _, depth := range []int{64, 256, 512} {
		b.Run(strconv.Itoa(depth), func(b *testing.B) {
			var source strings.Builder
			source.WriteString("tree: ")
			for i := range depth {
				fmt.Fprintf(&source, "&n%d {z: &v%d x, a: *v%d, y: ", i, i, i)
			}
			source.WriteString("{}" + strings.Repeat("}", depth) + "\nrefs: [")
			for i := depth - 1; i >= 0; i-- {
				fmt.Fprintf(&source, "*n%d, ", i)
			}
			source.WriteString("]")
			benchmarkRecursiveKeySort(b, source.String(), `.refs[].z | parent | sort_keys(select(.y[])) | select(false)`)
		})
	}
}

func BenchmarkSortKeysLongSelectors(b *testing.B) {
	docs, err := ReadDocuments(strings.NewReader("{}\n---\n{}"), NewYamlDecoder(ConfiguredYamlPreferences))
	if err != nil {
		b.Fatal(err)
	}
	nav := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewDataTreeNavigator()
	for _, depth := range []int{32, 128, 512} {
		for _, tc := range []struct{ name, path string }{
			{"piped", strings.Repeat(".x | ", depth)},
			{"dotted", strings.Repeat(".x", depth) + " | "},
		} {
			expr, err := getExpressionParser().ParseExpression("sort_keys(" + tc.path + `select(has("x")))`)
			if err != nil {
				b.Fatal(err)
			}
			b.Run(tc.name+"/"+strconv.Itoa(depth), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := nav.GetMatchingNodes(Context{MatchingNodes: docs}, expr); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkSortKeysScalarResults(b *testing.B) {
	for _, count := range []int{256, 16384} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			source := "[" + strings.Repeat("1, ", count) + "]"
			benchmarkRecursiveKeySort(b, source, ".[] | sort_keys(kind) | select(false)")
		})
	}
}

func BenchmarkSortKeysWideAnchoredMap(b *testing.B) {
	for _, width := range []int{256, 8192} {
		var declarations, constrained strings.Builder
		constrained.WriteString("z: &v 1\na: *v\n")
		for i := width; i > 0; i-- {
			fmt.Fprintf(&declarations, "key%05d: &v%d value\n", i, i)
			fmt.Fprintf(&constrained, "key%05d: value\n", i)
		}
		b.Run(strconv.Itoa(width)+"/declarations", func(b *testing.B) { benchmarkRecursiveKeySort(b, declarations.String(), "sort_keys(.)") })
		b.Run(strconv.Itoa(width)+"/constrained", func(b *testing.B) { benchmarkRecursiveKeySort(b, constrained.String(), "sort_keys(.)") })
	}
}

func BenchmarkSortKeysSortedParent(b *testing.B) {
	for _, count := range []int{1024, 4096} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			var source strings.Builder
			for i := range count {
				fmt.Fprintf(&source, "k%05d: {z: &v value, a: *v}\n", i)
			}
			benchmarkRecursiveKeySort(b, source.String(), "sort_keys(..)")
		})
	}
}

func BenchmarkSortKeysDisjointTargets(b *testing.B) {
	for _, size := range []int{4, 8192} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			var source strings.Builder
			source.WriteString("y: {z: &a 1, a: *a}\nx: {y: {z: &b 2, a: *b}}\npayload:\n")
			for i := range size {
				fmt.Fprintf(&source, "  k%d: &v%d value\n", i, i)
			}
			benchmarkRecursiveKeySort(b, source.String(), `(., .x) | sort_keys(.y)`)
		})
	}
}

func BenchmarkSortKeysRetainedMap(b *testing.B) {
	for _, size := range []int{8, 8192} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			var source strings.Builder
			source.WriteString("key: &k name\ndata: {z: {")
			for i := range size {
				fmt.Fprintf(&source, "k%d: &v%d value, ", i, i)
			}
			source.WriteString("}, *k : explicit, a: *k}")
			benchmarkRecursiveKeySort(b, source.String(), "sort_keys(.data)")
		})
	}
}

func BenchmarkSortKeysRepeatedAliasTarget(b *testing.B) {
	for _, count := range []int{1, 128, 512} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			var source strings.Builder
			source.WriteString("bundle: &bundle {settings: &cfg {z: &v value, a: *v, enabled: {target: {b: 2, a: 1}}")
			for i := range 512 {
				fmt.Fprintf(&source, ", k%d: free", i)
			}
			source.WriteString("}, metadata: {z: &m info, a: *m}, flags: {enabled: true, ready: true}, constrained: {z: &f true, a: *f, free: true}, ? {z: last, a: first} : 1}\nrefs: [" + strings.Repeat("*bundle, ", count) + "]")
			input := source.String()
			b.Run("direct", func(b *testing.B) { benchmarkRecursiveKeySort(b, input, ".refs[].settings | sort_keys(.)") })
			b.Run("variable", func(b *testing.B) {
				benchmarkRecursiveKeySort(b, input, `.bundle.settings ref $target | .refs[] | sort_keys($target)`)
			})
			b.Run("bracket", func(b *testing.B) { benchmarkRecursiveKeySort(b, input, `.refs[] | sort_keys(.["settings"])`) })
			b.Run("comparison-key", func(b *testing.B) {
				benchmarkRecursiveKeySort(b, input, `.refs[] | sort_keys(select(.[""] > 0) | .settings) | select(false)`)
			})
			b.Run("keys-predicate", func(b *testing.B) {
				benchmarkRecursiveKeySort(b, input, `.refs[] | sort_keys(select(.flags | keys) | .settings) | select(false)`)
			})
			b.Run("sorted-map-iteration", func(b *testing.B) {
				benchmarkRecursiveKeySort(b, input, `.refs[] | sort_keys(select(.flags[]) | (.settings, .flags)) | select(false)`)
			})
			b.Run("constrained-map-iteration", func(b *testing.B) {
				benchmarkRecursiveKeySort(b, input, `.refs[] | sort_keys(select(.constrained[]) | (.settings, .constrained)) | select(false)`)
			})
			for _, tc := range []struct{ name, predicate string }{
				{"length", "length > 0"}, {"default", ".enabled // false"}, {"anchor", `anchor == "cfg"`},
				{"regex", `anchor | test("^cfg$")`}, {"regex-flags", `anchor | test("^cfg$"; "g")`},
				{"metadata", `di == 0 and line >= 0 and style == "flow"`},
			} {
				b.Run(tc.name, func(b *testing.B) {
					benchmarkRecursiveKeySort(b, input, ".refs[].settings | sort_keys(select("+tc.predicate+")) | select(false)")
				})
			}
			b.Run("two-fields", func(b *testing.B) {
				benchmarkRecursiveKeySort(b, input, ".refs[] | sort_keys(.settings, .metadata) | select(false)")
			})
			const filtered = ` | sort_keys(select(kind == "map") | .settings.enabled["target"]) | select(false)`
			b.Run("all-filtered", func(b *testing.B) { benchmarkRecursiveKeySort(b, input, ".refs[]"+filtered) })
			b.Run("one-selected", func(b *testing.B) { benchmarkRecursiveKeySort(b, input, "(.bundle, .refs[])"+filtered) })
		})
	}
}

func BenchmarkSortKeysSharedRecursiveSelection(b *testing.B) {
	settings := "{z: &v value, a: *v"
	for i := range 128 {
		settings += fmt.Sprintf(", k%d: data", i)
	}
	settings += "}"
	const expr = `.refs[].settings | sort_keys(..) | select(false)`
	for _, tc := range []struct{ name, entry string }{
		{"shared", "*bundle"},
		{"distinct", "{settings: " + settings + "}"},
	} {
		source := "bundle: &bundle {settings: " + settings + "}\nrefs: [" + strings.Repeat(tc.entry+", ", 128) + "]"
		b.Run(tc.name, func(b *testing.B) { benchmarkRecursiveKeySort(b, source, expr) })
	}
}

func BenchmarkSortKeysSharedMergeSource(b *testing.B) {
	for _, depth := range []int{1, 128} {
		b.Run(strconv.Itoa(depth), func(b *testing.B) {
			var source strings.Builder
			source.WriteString(strings.Repeat("{z: ", depth))
			source.WriteString("&s {")
			for i := range 4000 {
				fmt.Fprintf(&source, "k%05d: 1, ", i)
			}
			source.WriteString("}")
			source.WriteString(strings.Repeat(", <<: *s, b: 1}", depth))
			benchmarkRecursiveKeySort(b, source.String(), "sort_keys(..)")
		})
	}
}

// Restore map order and any nulls that bracket lookups converted to collections.
func benchmarkRecursiveKeySort(b *testing.B, source, expression string) {
	b.Helper()
	docs, err := ReadDocuments(strings.NewReader(source), NewYamlDecoder(ConfiguredYamlPreferences))
	if err != nil {
		b.Fatal(err)
	}
	root := docs.Front().Value.(*CandidateNode)
	type savedNode struct {
		content []*CandidateNode
		kind    Kind
		tag     string
	}
	original := make(map[*CandidateNode]savedNode)
	var save func(*CandidateNode)
	save = func(node *CandidateNode) {
		if node.Kind == MappingNode || node.Tag == "!!null" {
			original[node] = savedNode{node.Content, node.Kind, node.Tag}
		}
		for _, child := range node.Content {
			save(child)
		}
	}
	save(root)
	evaluator := ConfiguredYamlPreferences.WithAnchorPreservingKeySort().NewAllAtOnceEvaluator()
	b.ReportAllocs()
	for b.Loop() {
		for n, saved := range original {
			n.Content, n.Kind, n.Tag = saved.content, saved.kind, saved.tag
		}
		if _, err := evaluator.EvaluateNodes(expression, root); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSortKeysOperatorScenarios(t *testing.T) {
	for _, tt := range sortKeysOperatorScenarios {
		testScenario(t, &tt)
	}
	documentOperatorScenarios(t, "sort-keys", sortKeysOperatorScenarios)
}
