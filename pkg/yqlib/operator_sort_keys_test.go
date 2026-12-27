package yqlib

import (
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
	{
		description: "Sort keys while preserving YAML anchors",
		document:    "c: &c 0\na: *c\nb: 2",
		expression:  `sort_keys_preserve_anchors(.)`,
		expected: []string{
			"D0, P[], (!!map)::b: 2\nc: &c 0\na: *c\n",
		},
	},
	{
		description:    "Sort nested maps with anchors",
		subdescription: "Sorting the anchored keys alphabetically would put `b` before `z`, but `&other` itself contains a reference to `&base`.",
		document:       "z: &base {z: 1, a: 2}\nb: &other [*base]\na: *other",
		expression:     `sort_keys_preserve_anchors(..)`,
		expected: []string{
			"D0, P[], (!!map)::z: &base {a: 2, z: 1}\nb: &other [*base]\na: *other\n",
		},
	},
	{
		skipDoc:    true,
		document:   "c: &c 0\na: *c\nb: 2",
		expression: `sortKeys(.)`,
		expected: []string{
			"D0, P[], (!!map)::a: *c\nb: 2\nc: &c 0\n",
		},
	},
	{
		skipDoc:       true,
		document:      `{z: 1, a: 2}`,
		expression:    `sort_keys_preserve_anchors(error("bad selector"))`,
		expectedError: "bad selector",
	},
}

func TestSortKeysOperatorScenarios(t *testing.T) {
	for _, tt := range sortKeysOperatorScenarios {
		testScenario(t, &tt)
	}
	documentOperatorScenarios(t, "sort-keys", sortKeysOperatorScenarios)
}

// Reparse the result so each alias resolves as it would for a YAML reader.
func TestSortKeysPreserveAnchorsRoundTrip(t *testing.T) {
	for _, tt := range []struct{ name, input, expression, probe, want string }{
		{
			"alias in another pair", "c: &c 0\na: *c\nb: 2",
			`sort_keys_preserve_anchors(.)`, `.a | explode(.)`, "0",
		},
		{
			"declaration inside an array", "z: [{k: &v first}]\na: {ref: *v}",
			`sort_keys_preserve_anchors(..)`, `.a.ref | explode(.)`, "first",
		},
		{
			"child before parent and repeated selection", "z: {z: &x first, b: *x, a: 2}\na: *x\ny: 3",
			`sort_keys_preserve_anchors((.z, ., .z))`,
			`[(keys | join(",")), (.z | keys | join(",")), (.a | explode(.))] | join("/")`, "y,z,a/a,z,b/first",
		},
		{
			"parent before constrained child", "z: {z: &x first, b: *x, a: 2}\na: *x\ny: 3",
			`sort_keys_preserve_anchors(..)`,
			`[(keys | join(",")), (.z | keys | join(",")), (.a | explode(.))] | join("/")`, "y,z,a/a,z,b/first",
		},
		{
			"filtered overlapping maps", "z: {z: &x {z: &y first, a: *y, b: free}, a: *x, b: free}\na: *x\nb: free",
			`.. | sort_keys_preserve_anchors(select(kind | trim | startswith("map"))) | select((path | length) == 0)`,
			`[(.z.z | keys | join(",")), (.a.a | explode(.))] | join("/")`, "b,z,a/first",
		},
		{
			"filtered disjoint maps", "one: {z: &o a, a: *o}\ntwo: {z: &t b, a: *t, b: free}\nthree: {z: &h c, a: *h}",
			`(.one, .two, .three) | sort_keys_preserve_anchors(select(kind == "map")) | select(key == "two") | root`,
			`.two | [(keys | join(",")), (.a | explode(.))] | join("/")`, "b,z,a/b",
		},
		{
			"ordinary maps and sequences", "z: {z: 1, a: 2}\na: [2, 1]",
			`sort_keys_preserve_anchors(..)`,
			`[(keys | join(",")), (.z | keys | join(",")), (.a | join(","))] | join("/")`, "a,z/a,z/2,1",
		},
		{
			"anchor on a mapping key", "{&k z: one, a: *k}",
			`sort_keys_preserve_anchors(.)`, `.a | explode(.)`, "z",
		},
		{
			"alias renamed before sorting", "a: &y one\nz: &x two\nc: *y",
			`(.c alias = "x") | sort_keys_preserve_anchors(.)`, `.c | explode(.)`, "two",
		},
		{
			"alias following the selected map", "map: {z: &x first, a: &x second}\nafter: *x",
			`sort_keys_preserve_anchors(.map)`, `.after | explode(.)`, "second",
		},
		{
			"external alias before local redefinition", "outer: &x first\nm: {z: *x, b: &x second, a: *x, c: free}",
			`sort_keys_preserve_anchors(.m)`,
			`.m | [(keys | join(",")), (.z | explode(.)), (.a | explode(.))] | join("/")`, "c,z,b,a/first/second",
		},
		{
			"alphabetical order preserves all bindings", "c: &x first\nd: *x\na: &x second\nb: *x\ne: &x third",
			`sort_keys_preserve_anchors(.)`, `keys | join(",")`, "a,b,c,d,e",
		},
		{
			"equal values in merged documents", "z: &x same\ny: *x\n---\nb: &x same\na: *x",
			`select(di == 0) * select(di == 1) | sort_keys_preserve_anchors(..)`,
			`.z = "first" | .b = "second" | [(.y | explode(.)), (.a | explode(.))] | join(",")`, "first,second",
		},
		{
			"typed keys with the same spelling", "z: &v anchor\n'1': *v\n1: free",
			`sort_keys_preserve_anchors(.)`,
			`to_entries | [.[] | [(.key | tag), .key] | join(":")] | join(",")`, "!!str:z,!!str:1,!!int:1",
		},
		{
			"self-reference", "z: &tree {self: *tree}\na: *tree",
			`sort_keys_preserve_anchors(..)`, `.a | alias`, "tree",
		},
		{
			"alias key retains its map order", "key: &k name\ndata: {z: last, *k : value, a: first}",
			`sort_keys_preserve_anchors(.data)`, `.data | explode(.) | keys | join(",")`, "z,name,a",
		},
		{
			"literal merge spelling", `{"z":1,"<<":{"x":1},"a":2}`,
			`sort_keys_preserve_anchors(..)`, `keys | join(",")`, "<<,a,z",
		},
		{
			"quoted merge key with an alias", "base: &b {v: base}\ndata: {v: explicit, '<<': [*b], a: first}",
			`sort_keys_preserve_anchors(.data)`, `.data | keys | join(",")`, "v,<<,a",
		},
		{
			"empty merge source", "z: &base {}\ny: 1\n<<: [*base]\nb: 2",
			`sort_keys_preserve_anchors(.)`, `keys | join(",")`, "b,y,z,<<",
		},
		{
			"merge alias renamed to a nonempty source", "a: &b {v: merged}\nr: &x {}\nv: explicit\n<<: *x\nz: free",
			`(.["<<"] alias = "b") | sort_keys_preserve_anchors(.)`, `.v`, "merged",
		},
		{
			"merge tag on a different key", "s1: &a {v: first}\ns2: &b {v: second}\ndata: {!!merge z: *a, <<: *b}",
			`sort_keys_preserve_anchors(.data)`, `.data | keys | join(",")`, "z,<<",
		},
		{
			"predicate adds an alias between visits", "cfg: {z: &x before, b: *x}\nref: *x\nticks: [u, a]",
			`.ticks[] | sort_keys_preserve_anchors(select(. as $k | root | .cfg[$k] = .ref) | root | .cfg) | select(. == "a") | root`,
			`.cfg | [(keys | join(",")), (.a | explode(.))] | join("/")`, "z,a,b,u/before",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			expression := tt.expression + " | to_yaml | from_yaml | " + tt.probe
			got, err := NewStringEvaluator().EvaluateAll(expression, tt.input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(got) != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSortKeysPreserveAnchorsMerge(t *testing.T) {
	previous := ConfiguredYamlPreferences.FixMergeAnchorToSpec
	t.Cleanup(func() { ConfiguredYamlPreferences.FixMergeAnchorToSpec = previous })
	const input = "z: &base {v: base}\nv: explicit\n<<: *base\na: *base"
	const expression = `sort_keys_preserve_anchors(.) | to_yaml | from_yaml | [(keys | join(",")), .v] | join("/")`
	for _, tt := range []struct {
		spec bool
		want string
	}{{false, "z,v,<<,a/base"}, {true, "v,z,<<,a/explicit"}} {
		ConfiguredYamlPreferences.FixMergeAnchorToSpec = tt.spec
		got, err := NewStringEvaluator().Evaluate(expression, input, NewYamlEncoder(ConfiguredYamlPreferences), NewYamlDecoder(ConfiguredYamlPreferences))
		if err != nil || strings.TrimSpace(got) != tt.want {
			t.Errorf("spec %t, got %q, want %q, error %v", tt.spec, got, tt.want, err)
		}
	}
}

func TestSortKeysReusableSelectors(t *testing.T) {
	for _, tc := range []struct {
		selector string
		reuse    bool
	}{
		{`root`, true},
		{`select(key | contains("name")) | .settings[0]`, true},
		{`select(.tags | contains(["prod"]))`, true},
		{`select(kind | startswith("m") or endswith("p"))`, true},
		{`select((.stage | trim) == "prod")`, true},
		{`select(. == strenv(STAGE)) | root | .data`, true},
		{`select((kind | envsubst) == "map")`, true},
		{`env(SETTINGS)`, false},
		{`select((length + 1) % 2 == 0)`, true},
		{`if length * 2 > 3 then .settings else .other end`, true},
		{`select(.left * .right)`, false},
		{`select(kind | startswith((root | .a = "x") | "m"))`, false},
		{`select(keys[])`, true},
		{`keys[]`, false},
		{`array_to_map`, false},
	} {
		expr, err := getExpressionParser().ParseExpression(tc.selector)
		if err != nil {
			t.Fatal(err)
		}
		if got := selectsExistingMaps(expr, false); got != tc.reuse {
			t.Errorf("%s: reuse was %t, want %t", tc.selector, got, tc.reuse)
		}
	}
}

func BenchmarkSortKeysPreserveAnchors(b *testing.B) {
	for _, size := range []int{64, 512} {
		var deep, wide strings.Builder
		wide.WriteString("z: &v value\na: *v\nticks: [" + strings.Repeat("0,", size) + "]\n")
		for i := range size {
			name := "v" + strconv.Itoa(i)
			deep.WriteString("{z: &" + name + " value, a: *" + name + ", zz: ")
			wide.WriteString(name + ": value\n")
		}
		deep.WriteString("{}" + strings.Repeat("}", size))
		rows := "{z: [" + strings.Repeat("{z: &n 1, a: *n},", size) + "], a: *n}"
		for _, tc := range []struct{ name, input, expression string }{
			{"traversal", deep.String(), ".."},
			{"recursive", deep.String(), "sort_keys_preserve_anchors(..)"},
			{"filtered", deep.String(), `.. | sort_keys_preserve_anchors(select(kind | trim | startswith("map")))`},
			{"shared", wide.String(), ".ticks[] | sort_keys_preserve_anchors(root)"},
			{"rows", rows, "sort_keys_preserve_anchors(.)"},
			{"siblings", "[{z: 1, a: 0}, " + rows + ", {a: 1, z: 2}]", ".[] | sort_keys_preserve_anchors(.)"},
		} {
			b.Run(tc.name+"/"+strconv.Itoa(size), func(b *testing.B) {
				docs, err := ReadDocuments(strings.NewReader(tc.input), NewYamlDecoder(ConfiguredYamlPreferences))
				if err != nil {
					b.Fatal(err)
				}
				evaluator := NewAllAtOnceEvaluator()
				b.ReportAllocs()
				for b.Loop() {
					if _, err := evaluator.EvaluateCandidateNodes(tc.expression, docs); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
