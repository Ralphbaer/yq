package yqlib

import (
	"cmp"
	"encoding/binary"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"time"

	yaml "go.yaml.in/yaml/v4"
)

func isAnchorSource(def, source *CandidateNode) bool {
	if def == nil || source == nil {
		return false
	}
	return def == source || (def.Anchor == source.Anchor && def.anchorOrigin() == source.anchorOrigin())
}

// An expression can edit one of several copies of the same declaration.
func (s *sortKeyScan) matches(def, source *CandidateNode) bool {
	if def == source {
		return true
	}
	if !isAnchorSource(def, source) || def.Kind != source.Kind || def.Tag != source.Tag {
		return false
	}
	if def.Kind == ScalarNode && def.Value == source.Value {
		return true
	}
	return s.values.id(def) == s.values.id(source)
}

func scalarAnchorValue(n *CandidateNode) any {
	switch n.Tag {
	case "!!null":
		return nil
	case "!!int":
		if value, ok := new(big.Int).SetString(strings.ReplaceAll(n.Value, "_", ""), 0); ok {
			return value.String()
		}
	case "!!float":
		return decimalAnchorValue(n.Value)
	case "!!bool", "!!timestamp", "!!binary":
		var value any
		if err := (&yaml.Node{Kind: yaml.ScalarNode, Tag: n.Tag, Value: n.Value}).Decode(&value); err == nil {
			if instant, ok := value.(time.Time); ok {
				var tail string
				if i := strings.IndexAny(n.Value, ".,"); i >= 0 {
					fraction := n.Value[i+1:]
					end := strings.IndexFunc(fraction, func(r rune) bool { return r < '0' || r > '9' })
					if end != -1 {
						fraction = fraction[:end]
					}
					if len(fraction) > 9 {
						tail = strings.TrimRight(fraction[9:], "0")
					}
				}
				return struct {
					time.Time
					fraction string
				}{instant.UTC(), tail}
			}
			return value
		}
	}
	return n.Value
}

var decimalAnchorSpelling = regexp.MustCompile(`^([+-]?)([0-9]*)(?:\.([0-9]*))?(?:[eE]([+-]?[0-9]+))?$`)

// Compare decimal notation exactly without expanding a potentially large exponent.
func decimalAnchorValue(raw string) any {
	text := strings.ToLower(strings.ReplaceAll(raw, "_", ""))
	switch text {
	case ".inf", "+.inf":
		return ".inf"
	case "-.inf", ".nan":
		return text
	}
	// The YAML reader also accepts integer notations under an explicit float tag.
	digitsAfterSign := strings.TrimLeft(text, "+-")
	if len(digitsAfterSign) > 1 && digitsAfterSign[0] == '0' {
		if integer, ok := new(big.Int).SetString(text, 0); ok {
			text = integer.String()
		}
	}
	parts := decimalAnchorSpelling.FindStringSubmatch(text)
	if parts == nil || parts[2] == "" && parts[3] == "" {
		return raw
	}
	mantissa := strings.TrimLeft(parts[2]+parts[3], "0")
	digits := strings.TrimRight(mantissa, "0")
	if digits == "" {
		if strings.HasPrefix(raw, "-") {
			return [2]string{"-0", "0"}
		}
		return [2]string{"0", "0"}
	}
	var exponent big.Int
	if parts[4] != "" {
		exponent.SetString(parts[4], 10)
	}
	shift := len(mantissa) - len(digits) - len(parts[3])
	exponent.Add(&exponent, big.NewInt(int64(shift)))
	if parts[1] == "-" {
		digits = "-" + digits
	}
	return [2]string{digits, exponent.String()}
}

type anchorValue struct {
	kind  Kind
	tag   string
	value any
}

// Intern each distinct value once. Sequence elements stay ordered, while
// a mapping is identified by its key/value associations in any presentation order.
type anchorValueIndex struct {
	nodes      map[*CandidateNode]uint64
	values     map[anchorValue]uint64
	mergedKeys map[*CandidateNode]map[string]bool
}

func (index *anchorValueIndex) id(n *CandidateNode) uint64 {
	if id := index.nodes[n]; id != 0 {
		return id
	}
	if index.nodes == nil {
		index.nodes = make(map[*CandidateNode]uint64)
		index.values = make(map[anchorValue]uint64)
	}
	value := anchorValue{kind: n.Kind, tag: n.Tag}
	switch n.Kind {
	case MappingNode:
		pairs := make([][2]uint64, len(n.Content)/2)
		for i := range pairs {
			pairs[i] = [2]uint64{index.id(n.Content[2*i]), index.id(n.Content[2*i+1])}
		}
		explicitOrder, mergeOrder := index.mergeOrder(n.Content, pairs)
		associations := encodeAnchorPairs(pairs)
		if len(explicitOrder) == 0 && len(mergeOrder) == 0 {
			value.value = associations
		} else {
			value.value = [3]string{associations, encodeAnchorPairs(explicitOrder), encodeAnchorPairs(mergeOrder)}
		}
	case SequenceNode:
		var ids []byte
		for _, child := range n.Content {
			ids = binary.AppendUvarint(ids, index.id(child))
		}
		value.value = string(ids)
	case AliasNode:
		value.value = struct {
			name   string
			source anchorIdentity
		}{n.Value, n.Alias.anchorOrigin()}
	default:
		value.value = scalarAnchorValue(n)
	}
	id := index.values[value]
	if id == 0 {
		id = uint64(len(index.values)) + 1
		index.values[value] = id
	}
	index.nodes[n] = id
	return id
}

func encodeAnchorPairs(pairs [][2]uint64) string {
	slices.SortFunc(pairs, func(a, b [2]uint64) int {
		if c := cmp.Compare(a[0], b[0]); c != 0 {
			return c
		}
		return cmp.Compare(a[1], b[1])
	})
	var ids []byte
	for _, pair := range pairs {
		ids = binary.AppendUvarint(ids, pair[0])
		ids = binary.AppendUvarint(ids, pair[1])
	}
	return string(ids)
}

// Moving an explicit key across a merge changes legacy lookup only when the
// merge can supply that key. Two merge keys can also compete with each other.
func (index *anchorValueIndex) mergeOrder(content []*CandidateNode, pairs [][2]uint64) (explicit, inherited [][2]uint64) {
	for i := 1; i < len(pairs); i++ {
		if content[2*i].Tag != "!!merge" {
			continue
		}
		var keys map[string]bool
		for j := range i {
			key := content[2*j]
			isMerge := key.Tag == "!!merge"
			if !isMerge && ConfiguredYamlPreferences.FixMergeAnchorToSpec {
				continue
			}
			if keys == nil {
				keys = index.inheritedKeys(content[2*i+1])
			}
			if isMerge {
				previous := index.inheritedKeys(content[2*j+1])
				if previous != nil && keys != nil {
					shared := false
					for name := range previous {
						if keys[name] {
							shared = true
							break
						}
					}
					if !shared {
						continue
					}
				}
				inherited = append(inherited, [2]uint64{pairs[j][1], pairs[i][1]})
			} else if keys == nil || keys[key.Value] {
				explicit = append(explicit, [2]uint64{pairs[j][0], pairs[i][1]})
			}
		}
	}
	return explicit, inherited
}

// Walk merge links and mapping keys without expanding values or revisiting
// shared or recursive maps. A name-only alias has an unknown set of keys.
func (index *anchorValueIndex) inheritedKeys(root *CandidateNode) map[string]bool {
	if root.Kind == AliasNode {
		root = root.Alias
	}
	if keys, ok := index.mergedKeys[root]; ok {
		return keys
	}
	keys := make(map[string]bool)
	seen := make(map[*CandidateNode]bool)
	known := true
	var visit func(*CandidateNode)
	visit = func(n *CandidateNode) {
		if n == nil {
			known = false
			return
		}
		if seen[n] {
			return
		}
		seen[n] = true
		switch n.Kind {
		case AliasNode:
			visit(n.Alias)
		case SequenceNode:
			for _, child := range n.Content {
				visit(child)
			}
		case MappingNode:
			for i := 0; i < len(n.Content); i += 2 {
				if n.Content[i].Tag == "!!merge" {
					visit(n.Content[i+1])
				} else {
					keys[n.Content[i].Value] = true
				}
			}
		}
	}
	visit(root)
	if !known {
		keys = nil
	}
	if index.mergedKeys == nil {
		index.mergedKeys = make(map[*CandidateNode]map[string]bool)
	}
	index.mergedKeys[root] = keys
	return keys
}
