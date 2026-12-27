package yqlib

import (
	"cmp"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"time"

	yaml "go.yaml.in/yaml/v4"
)

type sortKeyMap struct {
	node        *CandidateNode
	depth       int
	entries     []sortKeyEntry
	constrained bool
}

type sortKeyEntry struct {
	mapping  *sortKeyMap
	parent   *sortKeyEntry
	offset   int
	key      string
	requires []*sortKeyEntry
	active   bool
	emitted  bool
}

type sortKeyEvent struct {
	node     *CandidateNode
	entry    *sortKeyEntry
	bound    *sortKeyEvent
	next     *sortKeyEvent
	previous *sortKeyEvent
}

type sortKeyScan struct {
	targets   map[*CandidateNode]bool
	maps      []*sortKeyMap
	anchors   map[string][]sortKeyEvent
	names     []string
	uses      map[*CandidateNode]*CandidateNode
	last      map[string]*CandidateNode
	values    anchorValueIndex
	repaired  bool
	misplaced map[string]bool
}

func sortAnchoredKeys(root *CandidateNode, targets map[*CandidateNode]bool, plan sortKeyPlan, documents *sortKeyDocuments) {
	scan := sortKeyScan{targets: targets, anchors: make(map[string][]sortKeyEvent)}
	scan.collect(root, nil)
	for _, m := range scan.maps {
		plan.sortPlainKeys(m.node)
	}
	if len(scan.anchors) == 0 {
		return
	}
	positions := make(map[*CandidateNode]int)
	alphabetical, final := sortKeyBindings(root, plan, positions)
	scan.uses = make(map[*CandidateNode]*CandidateNode)
	scan.last = make(map[string]*CandidateNode)
	for _, name := range scan.names {
		scan.orderUses(root, name, alphabetical, final[name], positions, documents)
	}
	if scan.preserves(alphabetical, final) {
		return
	}
	if scan.tryOrder(root, plan) {
		return
	}
	if scan.repaired {
		relaxed := false
		for name := range scan.last {
			if _, _, used := documents.boundary(root, name); !used {
				delete(scan.last, name)
				relaxed = true
			}
		}
		for name, events := range scan.anchors {
			if orderCopiedDeclarations(events, nil, false) {
				delete(scan.misplaced, name)
				relaxed = true
			}
		}
		if relaxed {
			// Prefer a readable merged result over a hypothetical use in a later document.
			for _, m := range scan.maps {
				delete(plan, m.node)
				plan.sortPlainKeys(m.node)
			}
			if scan.preserves(alphabetical, final) || scan.tryOrder(root, plan) {
				return
			}
		}
	}
	// An earlier expression may have assembled entries no permutation can repair.
	for _, m := range scan.maps {
		delete(plan, m.node)
	}
}

func (s *sortKeyScan) tryOrder(root *CandidateNode, plan sortKeyPlan) bool {
	for _, m := range s.maps {
		m.constrained = false
		for i := range m.entries {
			e := &m.entries[i]
			e.requires = e.requires[:0]
			e.active, e.emitted = false, false
		}
	}
	for _, name := range s.names {
		s.constrain(name)
	}
	for _, m := range s.maps {
		if !m.sort(plan) {
			return false
		}
	}
	uses, last := sortKeyBindings(root, plan, nil)
	return s.preserves(uses, last)
}

func (s *sortKeyScan) collect(node *CandidateNode, entry *sortKeyEntry) {
	name := node.Anchor
	if node.Kind == AliasNode {
		name = node.Value
	}
	if name != "" {
		if len(s.anchors[name]) == 0 {
			s.names = append(s.names, name)
		}
		s.anchors[name] = append(s.anchors[name], sortKeyEvent{node: node, entry: entry})
	}
	if !node.CanVisitValues() {
		return
	}
	if !s.targets[node] {
		for _, child := range node.Content {
			s.collect(child, entry)
		}
		return
	}
	delete(s.targets, node)
	m := &sortKeyMap{node: node, entries: make([]sortKeyEntry, len(node.Content)/2)}
	if entry != nil {
		m.depth = entry.mapping.depth + 1
	}
	s.maps = append(s.maps, m)
	for i := range m.entries {
		child := &m.entries[i]
		*child = sortKeyEntry{mapping: m, parent: entry, offset: 2 * i, key: node.Content[2*i].Value}
		s.collect(node.Content[2*i], child)
		s.collect(node.Content[2*i+1], child)
	}
}

// Record the preceding declaration that a YAML reader sees for each use.
func (s *sortKeyScan) orderUses(root *CandidateNode, name string, after map[*CandidateNode]*CandidateNode, alphaLast *CandidateNode, positions map[*CandidateNode]int, docs *sortKeyDocuments) {
	events := s.anchors[name]
	if len(events) < 2 {
		return
	}
	defs := make(map[*CandidateNode]*sortKeyEvent)
	var origins map[anchorIdentity][]*sortKeyEvent
	var first, last *sortKeyEvent
	for i := range events {
		e := &events[i]
		if e.node.Kind != AliasNode {
			defs[e.node] = e
			if first == nil {
				first = e
			} else {
				last.next = e
				e.previous = last
			}
			last = e
		}
	}
	if first == nil {
		return // This sort cannot move a declaration across uses of this name.
	}
	definitionCount := len(defs)
	terminal := definitionCount > 1
	if terminal && alphaLast != last.node {
		_, terminal, _ = docs.boundary(root, name)
	}
	if terminal {
		s.last[name] = last.node
	}
	var current *sortKeyEvent
	repaired, matchesAlphabetical := false, true
	for i := range events {
		e := &events[i]
		if e.node.Kind != AliasNode {
			current = e
			continue
		}
		def := current
		source := e.node.Alias
		alpha := after[e.node]
		// A merge can place a copied use before its definition. Keep the
		// visible declaration when it agrees with the source. Otherwise a
		// unique retained copy, or the old alphabetical order, can identify it.
		if source != nil && source.Anchor == name && (current == nil || !s.matches(current.node, source)) {
			local := defs[alpha]
			if alpha == nil || !s.matches(alpha, source) {
				local = s.matchingDefinition(source, events, defs, &origins)
			}
			var outside *CandidateNode
			if current == nil || local == nil {
				outside, _, _ = docs.boundary(root, name)
			}
			if s.matches(outside, source) {
				def = nil
			} else if local != nil {
				def = local
			}
		} else if current == nil && source == nil && definitionCount == 1 && root.GetDocument() == 0 {
			// A name-only alias in a later document can refer to the preceding stream.
			if prior, _, _ := docs.boundary(root, name); prior == nil {
				def = first
			}
		}
		e.bound = def
		s.uses[e.node] = nodeOf(def)
		repaired = repaired || def != current
		matchesAlphabetical = matchesAlphabetical && nodeOf(def) == alpha
	}
	s.repaired = s.repaired || repaired
	if repaired && definitionCount > 1 {
		if !orderCopiedDeclarations(events, positions, matchesAlphabetical) {
			if s.misplaced == nil {
				s.misplaced = make(map[string]bool)
			}
			s.misplaced[name] = true
		}
		if !matchesAlphabetical && terminal {
			if _, _, used := docs.boundary(root, name); !used {
				delete(s.last, name)
			}
		}
	}

	if repaired && matchesAlphabetical && terminal {
		s.last[name] = alphaLast
	}
}

// A merge can reverse the declarations themselves. When alphabetical order
// retains this name's bindings, use that order. Otherwise declarations from
// the same input can be tried in their original source order.
func orderCopiedDeclarations(events []sortKeyEvent, positions map[*CandidateNode]int, alphabetical bool) bool {
	type declaration struct {
		event        *sortKeyEvent
		line, column int
	}
	var declarations []declaration
	var document *CandidateNode
	for i := range events {
		e := &events[i]
		if e.node.Kind == AliasNode {
			continue
		}
		position := declaration{event: e, line: positions[e.node]}
		if !alphabetical {
			origin := e.node.anchorOrigin().source.Value()
			if origin == nil || origin.Line <= 0 || origin.Column <= 0 {
				return false
			}
			position.line, position.column = origin.Line, origin.Column
			for origin.Parent != nil {
				origin = origin.Parent
			}
			if document != nil && document != origin {
				return false
			}
			document = origin
		}
		declarations = append(declarations, position)
	}
	if len(declarations) < 2 {
		return false
	}
	slices.SortStableFunc(declarations, func(a, b declaration) int {
		if order := cmp.Compare(a.line, b.line); order != 0 {
			return order
		}
		return cmp.Compare(a.column, b.column)
	})
	var prev *sortKeyEvent
	for _, declaration := range declarations {
		def := declaration.event
		def.previous, def.next = prev, nil
		if prev != nil {
			prev.next = def
		}
		prev = def
	}
	return true
}

func (s *sortKeyScan) constrain(name string) {
	events := s.anchors[name]
	var first, last *sortKeyEvent
	selfContained := true
	for i := range events {
		e := &events[i]
		if e.node.Kind == AliasNode {
			selfContained = selfContained && e.bound != nil && e.bound.entry == e.entry
		} else {
			if e.previous == nil {
				first = e
			}
			if e.next == nil {
				last = e
			}
		}
	}
	if first == nil {
		return
	}
	terminal := s.last[name] != nil

	for i := range events {
		e := &events[i]
		if e.node.Kind == AliasNode {
			if e.bound == nil {
				keepKeyBefore(e.entry, first.entry)
			} else {
				keepKeyBefore(e.bound.entry, e.entry)
				if !s.misplaced[name] && !selfContained && e.bound.next != nil {
					keepKeyBefore(e.entry, e.bound.next.entry)
				}
			}
		} else if s.misplaced[name] {
			// The original declaration order already contradicts the retained uses.
			continue
		} else if selfContained {
			if terminal {
				keepKeyBefore(e.entry, last.entry)
			}
		} else if e.next != nil {
			keepKeyBefore(e.entry, e.next.entry)
		}
	}
}

func (s *sortKeyScan) matchingDefinition(source *CandidateNode, events []sortKeyEvent, matches map[*CandidateNode]*sortKeyEvent, origins *map[anchorIdentity][]*sortKeyEvent) *sortKeyEvent {
	if def, ok := matches[source]; ok {
		return def
	}
	if *origins == nil {
		*origins = make(map[anchorIdentity][]*sortKeyEvent)
		for i := range events {
			def := &events[i]
			if def.node.Kind != AliasNode {
				origin := def.node.anchorOrigin()
				(*origins)[origin] = append((*origins)[origin], def)
			}
		}
	}
	var match *sortKeyEvent
	for _, event := range (*origins)[source.anchorOrigin()] {
		if s.matches(event.node, source) {
			if match != nil {
				match = nil
				break
			}
			match = event
		}
	}
	matches[source] = match
	return match
}

func nodeOf(e *sortKeyEvent) *CandidateNode {
	if e == nil {
		return nil
	}
	return e.node
}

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
	if def.Kind == ScalarNode {
		return def.Value == source.Value || scalarAnchorValue(def) == scalarAnchorValue(source)
	}
	return s.values.id(def) == s.values.id(source)
}

func scalarAnchorValue(n *CandidateNode) any {
	switch n.Tag {
	case "!!null":
		return nil
	case "!!int":
		if value, ok := parseBigInt(n.Value); ok {
			return value.String()
		}
	case "!!bool", "!!float", "!!timestamp", "!!binary":
		var value any
		if err := (&yaml.Node{Kind: yaml.ScalarNode, Tag: n.Tag, Value: n.Value}).Decode(&value); err == nil {
			switch v := value.(type) {
			case time.Time:
				return v.UTC()
			case float64:
				if v == 0 {
					return uint64(0)
				}
				if math.IsNaN(v) {
					return math.Float64bits(math.NaN())
				}
				return math.Float64bits(v)
			default:
				return v
			}
		}
	}
	return n.Value
}

type anchorValue struct {
	kind  Kind
	tag   string
	value any
}

// Intern each distinct value once. Sequence elements stay ordered, while
// a mapping is identified by its key/value associations in any presentation order.
type anchorValueIndex struct {
	nodes  map[*CandidateNode]uint64
	values map[anchorValue]uint64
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
		value.value = string(ids)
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

func sortKeyBindings(root *CandidateNode, plan sortKeyPlan, positions map[*CandidateNode]int) (map[*CandidateNode]*CandidateNode, map[string]*CandidateNode) {
	uses := make(map[*CandidateNode]*CandidateNode)
	active := make(map[string]*CandidateNode)
	var visit func(*CandidateNode)
	visit = func(n *CandidateNode) {
		if n.Kind == AliasNode {
			uses[n] = active[n.Value]
			return
		}
		if n.Anchor != "" {
			active[n.Anchor] = n
			if positions != nil {
				positions[n] = len(positions)
			}
		}
		if n.CanVisitValues() {
			content := n.Content
			if sorted, ok := plan[n]; ok {
				content = sorted
			}
			for _, child := range content {
				visit(child)
			}
		}
	}
	visit(root)
	return uses, active
}

func (s *sortKeyScan) preserves(uses map[*CandidateNode]*CandidateNode, last map[string]*CandidateNode) bool {
	for alias, binding := range s.uses {
		if uses[alias] != binding {
			return false
		}
	}
	for name, binding := range s.last {
		if last[name] != binding {
			return false
		}
	}
	return true
}

type sortKeyPositions struct {
	defs, uses []int
	nodes      []*CandidateNode
}

type sortKeyScope struct {
	start, end int
	names      map[string]sortKeyPositions
}
type sortKeyDocuments map[*CandidateNode]sortKeyScope

// Disjoint selections share a document index. A detached copy can retain a
// Parent that no longer contains it.
func (docs *sortKeyDocuments) boundary(root *CandidateNode, name string) (incoming *CandidateNode, escaping, used bool) {
	if root.Parent == nil {
		return nil, true, false
	}
	scope, ok := (*docs)[root]
	if !ok {
		doc := root
		for doc.Parent != nil && slices.Contains(doc.Parent.Content, doc) {
			doc = doc.Parent
		}
		if doc == root {
			return nil, true, false
		}
		if *docs == nil {
			*docs = make(sortKeyDocuments)
		}
		names := make(map[string]sortKeyPositions)
		position := 0
		var index func(*CandidateNode)
		index = func(n *CandidateNode) {
			start := position
			position++
			if n.Kind == AliasNode {
				p := names[n.Value]
				p.uses = append(p.uses, start)
				names[n.Value] = p
			} else if n.Anchor != "" {
				p := names[n.Anchor]
				p.defs = append(p.defs, start)
				p.nodes = append(p.nodes, n)
				names[n.Anchor] = p
			}
			if n.CanVisitValues() {
				for _, child := range n.Content {
					index(child)
				}
			}
			if n.Kind == MappingNode {
				(*docs)[n] = sortKeyScope{start, position, names}
			}
		}
		index(doc)
		scope = (*docs)[root]
	}
	p := scope.names[name]
	def, _ := slices.BinarySearch(p.defs, scope.end)
	use, _ := slices.BinarySearch(p.uses, scope.end)
	prior, _ := slices.BinarySearch(p.defs, scope.start)
	if prior > 0 {
		incoming = p.nodes[prior-1]
	}
	used = use < len(p.uses) && (def == len(p.defs) || p.uses[use] < p.defs[def])
	return incoming, def == len(p.defs) || used, used
}

// Only the map where the two entries diverge can change the event order.
func keepKeyBefore(before, after *sortKeyEntry) {
	if before == nil || after == nil {
		return
	}
	for before.mapping.depth > after.mapping.depth {
		before = before.parent
	}
	for after.mapping.depth > before.mapping.depth {
		after = after.parent
	}
	for before.parent != after.parent {
		before, after = before.parent, after.parent
	}
	if before != after && before.mapping == after.mapping {
		if len(after.requires) == 0 || after.requires[len(after.requires)-1] != before {
			after.requires = append(after.requires, before)
		}
		if compareSortKeys(before, after) > 0 {
			before.mapping.constrained = true
		}
	}
}

func compareSortKeys(a, b *sortKeyEntry) int {
	if order := strings.Compare(a.key, b.key); order != 0 {
		return order
	}
	return cmp.Compare(a.offset, b.offset)
}

func (m *sortKeyMap) sort(plan sortKeyPlan) bool {
	if !m.constrained {
		return true
	}
	if !ConfiguredYamlPreferences.FixMergeAnchorToSpec {
		m.preserveMergePrecedence()
	}
	order := make([]*sortKeyEntry, len(m.entries))
	for i := range m.entries {
		order[i] = &m.entries[i]
	}
	slices.SortFunc(order, compareSortKeys)
	content := make([]*CandidateNode, 0, len(m.node.Content))
	var emit func(*sortKeyEntry) bool
	emit = func(entry *sortKeyEntry) bool {
		if entry.emitted {
			return true
		}
		if entry.active {
			return false
		}
		entry.active = true
		slices.SortFunc(entry.requires, compareSortKeys)
		for _, previous := range entry.requires {
			if !emit(previous) {
				return false
			}
		}
		content = append(content, m.node.Content[entry.offset:entry.offset+2]...)
		entry.active = false
		entry.emitted = true
		return true
	}
	for _, entry := range order {
		if !emit(entry) {
			return false
		}
	}
	plan[m.node] = content
	return true
}

// In the legacy mode, a merge key can override an explicit key that precedes
// it. Keep entries on their original side when repairing the alphabetical plan.
func (m *sortKeyMap) preserveMergePrecedence() {
	var previous *sortKeyEntry
	start := 0
	for i := range m.entries {
		entry := &m.entries[i]
		keepKeyBefore(previous, entry)
		if m.node.Content[entry.offset].Tag == "!!merge" {
			for j := start; j < i; j++ {
				keepKeyBefore(&m.entries[j], entry)
			}
			previous, start = entry, i+1
		}
	}
}
