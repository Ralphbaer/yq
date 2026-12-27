package yqlib

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"weak"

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
	targets     map[*CandidateNode]bool
	maps        []*sortKeyMap
	anchors     map[string][]sortKeyEvent
	names       []string
	uses        map[*CandidateNode]*CandidateNode
	last        map[string]*CandidateNode
	comparisons map[[2]*CandidateNode]bool
	repaired    bool
	misplaced   map[string]bool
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
	var origins map[weak.Pointer[CandidateNode]][]*sortKeyEvent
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
			if local != nil {
				if current != nil {
					def = local
				} else if outside, _, _ := docs.boundary(root, name); !s.matches(outside, source) {
					def = local
				}
			}
		} else if current == nil && source == nil && definitionCount == 1 {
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
			origin := e.node.anchorOrigin().Value()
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

func (s *sortKeyScan) matchingDefinition(source *CandidateNode, events []sortKeyEvent, matches map[*CandidateNode]*sortKeyEvent, origins *map[weak.Pointer[CandidateNode]][]*sortKeyEvent) *sortKeyEvent {
	if def, ok := matches[source]; ok {
		return def
	}
	if *origins == nil {
		*origins = make(map[weak.Pointer[CandidateNode]][]*sortKeyEvent)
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

func sameKeyBinding(a, b *CandidateNode) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil || a.Kind != b.Kind || a.Tag != b.Tag || a.Anchor != b.Anchor {
		return false
	}
	if !a.CanVisitValues() {
		if a.Kind == AliasNode {
			return a.Value == b.Value && (a.Alias == b.Alias || isAnchorSource(a.Alias, b.Alias))
		}
		if a.Value == b.Value || a.Tag == "!!null" {
			return true
		}
		switch a.Tag {
		case "!!str":
			return false
		case "!!int":
			left, x := parseBigInt(a.Value)
			right, y := parseBigInt(b.Value)
			return !x || !y || left.Cmp(right) == 0
		case "!!bool", "!!float", "!!timestamp", "!!binary":
			var left, right any
			x := (&yaml.Node{Kind: yaml.ScalarNode, Tag: a.Tag, Value: a.Value}).Decode(&left)
			y := (&yaml.Node{Kind: yaml.ScalarNode, Tag: b.Tag, Value: b.Value}).Decode(&right)
			if x != nil || y != nil {
				return true
			}
			if lt, ok := left.(time.Time); ok {
				rt, ok := right.(time.Time)
				return ok && lt.Equal(rt)
			}
			if lf, ok := left.(float64); ok {
				rf, ok := right.(float64)
				return ok && cmp.Compare(lf, rf) == 0
			}
			return left == right
		default:
			// An application defines the meaning of a custom tag.
			return true
		}
	}
	left, right := a.Content, b.Content
	if len(left) != len(right) {
		return false
	}
	if a.Kind == MappingNode {
		// Sorting a copied mapping changes its presentation, not its value.
		left, _ = alphabeticalKeyContent(left)
		right, _ = alphabeticalKeyContent(right)
	}
	return slices.EqualFunc(left, right, sameKeyBinding)
}

func isAnchorSource(def, source *CandidateNode) bool {
	if def == nil || source == nil {
		return false
	}
	return def == source || (def.Anchor == source.Anchor && def.anchorOrigin() == source.anchorOrigin())
}

// The same declaration can be copied into several entries. Compare the values
// of such copies only when an expression may have changed one of them.
func (s *sortKeyScan) matches(def, source *CandidateNode) bool {
	if def == source {
		return true
	}
	if !isAnchorSource(def, source) {
		return false
	}
	if !def.CanVisitValues() {
		return sameKeyBinding(def, source)
	}
	pair := [2]*CandidateNode{def, source}
	if result, known := s.comparisons[pair]; known {
		return result
	}
	if s.comparisons == nil {
		s.comparisons = make(map[[2]*CandidateNode]bool)
	}
	result := sameKeyBinding(def, source)
	s.comparisons[pair] = result
	return result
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
