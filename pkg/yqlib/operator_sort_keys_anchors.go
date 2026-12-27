package yqlib

import (
	"container/heap"
	"container/list"
	"slices"
	"strings"
)

func sortKeysWithAnchors(d *dataTreeNavigator, context Context, selector *ExpressionNode) (Context, error) {
	var batch sortMapBatch
	if selector == nil || selector.Operation.OperationType == selfReferenceOpType {
		batch.add(context.MatchingNodes)
		batch.flush()
		return context, nil
	}

	var guards sortSelectionGuards
	canGroup := context.MatchingNodes.Len() > 1 && guards.compile(selector)
	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		input := el.Value.(*CandidateNode)
		if !canGroup || !guards.allow(input) {
			batch.flush() // This selector can observe or change an earlier match.
		}
		result, err := d.GetMatchingNodes(context.SingleReadonlyChildContext(input), selector)
		if err != nil {
			batch.flush() // Earlier inputs are still sorted when a later one fails.
			return Context{}, err
		}
		batch.add(result.MatchingNodes)
	}
	batch.flush()
	return context, nil
}

// A literal lookup can change a null into a collection or pad an array.
// Record only the input paths whose shapes must be checked before delaying a sort.
type sortInputField struct {
	parent   *sortInputField
	key      string
	required bool
	value    *CandidateNode
}

type sortSelectionGuards []*sortInputField

func (g *sortSelectionGuards) compile(expr *ExpressionNode) bool {
	_, safe := g.visit(expr, &sortInputField{})
	return safe
}

// A non-nil result identifies the input field forwarded by this expression.
// In particular, select evaluates its predicate and forwards the original node.
func (g *sortSelectionGuards) visit(expr *ExpressionNode, input *sortInputField) (*sortInputField, bool) {
	if expr == nil {
		return input, true
	}
	op := expr.Operation
	switch op.OperationType {
	case selfReferenceOpType:
		return input, true
	case pipeOpType, shortPipeOpType:
		left, safe := g.visit(expr.LHS, input)
		if !safe {
			return nil, false
		}
		return g.visit(expr.RHS, left)
	case selectOpType:
		_, safe := g.visit(expr.RHS, input)
		return input, safe
	case hasOpType, equalsOpType, notEqualsOpType, andOpType, orOpType:
		if _, safe := g.visit(expr.LHS, input); !safe {
			return nil, false
		}
		_, safe := g.visit(expr.RHS, input)
		return nil, safe
	case valueOpType, getKindOpType, getTagOpType, notOpType:
		return nil, true
	case stringInterpolationOpType:
		return nil, !strings.Contains(op.StringValue, `\(`)
	case traversePathOpType:
		_, err := parseInt(op.StringValue)
		return g.field(input, op.StringValue, err == nil)
	case traverseArrayOpType:
		if expr.RHS == nil || expr.RHS.Operation.OperationType != collectOpType || expr.RHS.RHS == nil {
			return nil, false
		}
		key := expr.RHS.RHS.Operation
		if key.OperationType != stringInterpolationOpType || strings.Contains(key.StringValue, `\`) {
			return nil, false
		}
		left, safe := g.visit(expr.LHS, input)
		if !safe {
			return nil, false
		}
		return g.field(left, key.StringValue, true)
	default:
		return nil, false
	}
}

func (g *sortSelectionGuards) field(input *sortInputField, key string, checkShape bool) (*sortInputField, bool) {
	if strings.ContainsAny(key, "*?") {
		return nil, false
	}
	if input == nil {
		return nil, !checkShape
	}
	if checkShape {
		// Register each prefix once, with parents before their children.
		start := len(*g)
		for p := input; p != nil && !p.required; p = p.parent {
			p.required = true
			*g = append(*g, p)
		}
		slices.Reverse((*g)[start:])
	}
	return &sortInputField{parent: input, key: key}, true
}

func (g sortSelectionGuards) allow(input *CandidateNode) bool {
	for _, field := range g {
		node := input
		if field.parent != nil {
			var known bool
			node, known = sortMapField(field.parent.value, field.key)
			if !known {
				return false
			}
		}
		if node != nil && node.Kind == AliasNode && node.Alias != nil {
			node = node.Alias
		}
		if node != nil && (node.Tag == "!!null" || node.Kind == SequenceNode || node.Kind == AliasNode) {
			return false
		}
		field.value = node
	}
	return true
}

// Missing fields and ordinary scalars produce no matches. Let the navigator
// handle merged or ambiguous fields before any later selection.
func sortMapField(parent *CandidateNode, field string) (*CandidateNode, bool) {
	var child *CandidateNode
	if parent != nil && parent.Kind == MappingNode {
		for i := 0; i < len(parent.Content); i += 2 {
			key := parent.Content[i]
			if isSortMergeKey(key) {
				return nil, false
			}
			if key.Value == field {
				if child != nil {
					return nil, false
				}
				child = parent.Content[i+1]
			}
		}
	}
	return child, true
}

type sortKeyOrder uint8

const (
	keepKeyOrder sortKeyOrder = iota
	alphabeticalKeyOrder
	checkAnchorBindings
)

func keyOrderFor(node *CandidateNode, presence map[*CandidateNode]bool) sortKeyOrder {
	if keysInOrder(node.Content) {
		return keepKeyOrder
	}
	merge := mergeKeyOrder(node.Content, nil)
	if merge == keepKeyOrder {
		return keepKeyOrder
	}
	if multiplePairsHaveAnchors(node.Content, presence) {
		return checkAnchorBindings
	}
	if merge == checkAnchorBindings {
		return keepKeyOrder // An alias to a merge source cannot be verified locally.
	}
	return alphabeticalKeyOrder
}

// A selector can return scalars or the same physical map many times. The
// original context supplies output multiplicity; only distinct maps need work.
type sortMapBatch struct {
	maps     []*CandidateNode
	selected map[*CandidateNode]sortKeyOrder
}

func (b *sortMapBatch) add(matches *list.List) {
	for el := matches.Front(); el != nil; el = el.Next() {
		node := el.Value.(*CandidateNode)
		if node.Kind != MappingNode {
			continue
		}
		if len(b.maps) != 0 {
			if node == b.maps[0] {
				continue
			}
			if _, seen := b.selected[node]; seen {
				continue
			}
			if b.selected == nil {
				b.selected = make(map[*CandidateNode]sortKeyOrder)
			}
			b.selected[node] = keepKeyOrder
		}
		b.maps = append(b.maps, node)
	}
}

func (b *sortMapBatch) flush() {
	if len(b.maps) == 0 {
		return
	}
	cache := sortKeyCache{selected: b.selected}
	if cache.selected != nil {
		cache.roots = make(map[*CandidateNode]*CandidateNode)
		presence := make(map[*CandidateNode]bool)
		for _, node := range b.maps {
			cache.selected[node] = keyOrderFor(node, presence)
		}
	}
	for _, node := range b.maps {
		order := cache.selected[node]
		if cache.selected == nil {
			order = keyOrderFor(node, nil)
		}
		if order != keepKeyOrder {
			cache.sortMap(node, order == checkAnchorBindings)
		}
	}
	*b = sortMapBatch{}
}

func keysInOrder(content []*CandidateNode) bool {
	for i := 2; i < len(content); i += 2 {
		if content[i].Value < content[i-2].Value {
			return false
		}
	}
	return true
}

func (c *sortKeyCache) sortMap(node *CandidateNode, needsIndex bool) {
	content := node.Content
	order := make([]int, len(content)/2)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return strings.Compare(content[2*i].Value, content[2*j].Value) })
	if needsIndex {
		if _, indexed := c.spans[node]; !indexed {
			if c.selected != nil {
				c.indexIfNeeded(c.outermost(node))
			}
			// References reached via aliases or constructed values can lie outside root.
			c.indexIfNeeded(node)
		}
		if !c.orderAnchoredKeys(node, order) {
			return
		}
	}

	// Move whole pairs so even keys with identical text retain their own value.
	node.Content = make([]*CandidateNode, len(content))
	for i, source := range order {
		copy(node.Content[2*i:2*i+2], content[2*source:2*source+2])
	}
}

// Events within a single pair cannot change order. Check the largest
// collection last so an unrelated payload often needs no traversal.
func multiplePairsHaveAnchors(content []*CandidateNode, cache map[*CandidateNode]bool) bool {
	largest := 0
	for i := 2; i < len(content); i += 2 {
		if len(content[i].Content)+len(content[i+1].Content) > len(content[largest].Content)+len(content[largest+1].Content) {
			largest = i
		}
	}
	hasAnchor := func(i int) bool { return hasSortAnchor(content[i], cache) || hasSortAnchor(content[i+1], cache) }
	found := false
	for i := 0; i < len(content); i += 2 {
		if i != largest && hasAnchor(i) {
			if found {
				return true
			}
			found = true
		}
	}
	return found && hasAnchor(largest)
}

func hasSortAnchor(node *CandidateNode, cache map[*CandidateNode]bool) bool {
	if node.Kind == AliasNode || node.Anchor != "" {
		return true
	}
	if !node.CanVisitValues() || len(node.Content) == 0 {
		return false
	}
	if found, ok := cache[node]; ok {
		return found
	}
	found := slices.ContainsFunc(node.Content, func(child *CandidateNode) bool { return hasSortAnchor(child, cache) })
	if cache != nil {
		cache[node] = found
	}
	return found
}

// Reusing the same node in two entries still emits two declarations.
type sortKeyBinding struct {
	entry *sortKeyEntry
	node  *CandidateNode
}

type keyAnchorEvent struct {
	node   *CandidateNode
	source sortKeyBinding
}

func (e *sortKeyEntry) record(node *CandidateNode, active map[string]sortKeyBinding) {
	if node.Kind == AliasNode {
		source := active[node.Value]
		e.events = append(e.events, keyAnchorEvent{node, source})
		if node == e.value || (e.value.Kind == SequenceNode && len(e.value.Content) == 1 && node == e.value.Content[0]) {
			e.mergeSource = source.node
		}
	} else {
		source := sortKeyBinding{e, node}
		active[node.Anchor] = source
		e.events = append(e.events, keyAnchorEvent{node, source})
	}
}

// Subtree spans refer to the declaration and alias tokens in emission order.
// Sorting nested keys preserves a subtree's incoming reads and final writes,
// so a recursive selector can reuse the same index across its selected maps.
type sortKeySpan struct{ start, end int }

type sortKeyCache struct {
	selected map[*CandidateNode]sortKeyOrder
	roots    map[*CandidateNode]*CandidateNode
	tokens   []*CandidateNode
	spans    map[*CandidateNode]sortKeySpan
	names    map[string]*sortKeyPositions
}

type sortKeyPositions struct{ all, declarations []int }

func (c *sortKeyCache) index(node *CandidateNode) {
	start := len(c.tokens)
	if node.Kind == AliasNode || node.Anchor != "" {
		name := node.Anchor
		if node.Kind == AliasNode {
			name = node.Value
		}
		positions := c.names[name]
		if positions == nil {
			positions = &sortKeyPositions{}
			c.names[name] = positions
		}
		positions.all = append(positions.all, start)
		if node.Kind != AliasNode {
			positions.declarations = append(positions.declarations, start)
		}
		c.tokens = append(c.tokens, node)
	}
	if node.CanVisitValues() {
		for _, child := range node.Content {
			c.index(child)
		}
	}
	if len(c.tokens) != start {
		c.spans[node] = sortKeySpan{start, len(c.tokens)}
	}
}

func (c *sortKeyCache) entryTokens(e *sortKeyEntry, names map[string]bool, active map[string]sortKeyBinding) {
	for _, node := range [2]*CandidateNode{e.key, e.value} {
		span := c.spans[node]
		if names == nil {
			for _, token := range c.tokens[span.start:span.end] {
				e.record(token, active)
			}
			continue
		}
		// Moving a pair can change only its first read before a declaration
		// and the last declaration visible to another pair, for each name.
		for name := range names {
			positions := c.names[name]
			i, _ := slices.BinarySearch(positions.all, span.start)
			if i < len(positions.all) && positions.all[i] < span.end {
				if first := c.tokens[positions.all[i]]; first.Kind == AliasNode {
					e.record(first, active)
				}
			}
			j, _ := slices.BinarySearch(positions.declarations, span.end)
			if j > 0 && positions.declarations[j-1] >= span.start {
				e.record(c.tokens[positions.declarations[j-1]], active)
			}
		}
	}
}

type sortKeyEntry struct {
	index       int
	key, value  *CandidateNode
	mergeSource *CandidateNode
	events      []keyAnchorEvent
	next        []*sortKeyEntry
	indegree    int
}

func (e *sortKeyEntry) after(other *sortKeyEntry) {
	if other != nil && other != e && (len(other.next) == 0 || other.next[len(other.next)-1] != e) {
		other.next = append(other.next, e)
		e.indegree++
	}
}

// The alphabetically first ready entry can always be emitted. Dependencies
// point forwards in input order, so there is always a ready entry.
type readySortKeys []*sortKeyEntry

func (h readySortKeys) Len() int           { return len(h) }
func (h readySortKeys) Less(i, j int) bool { return h[i].key.Value < h[j].key.Value }
func (h readySortKeys) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *readySortKeys) Push(x any)        { *h = append(*h, x.(*sortKeyEntry)) }
func (h *readySortKeys) Pop() any {
	last := len(*h) - 1
	e := (*h)[last]
	*h = (*h)[:last]
	return e
}

// Cache the highest selected map that needs an index. Siblings can share
// a long path through containers whose keys already have their final order.
func (c *sortKeyCache) outermost(node *CandidateNode) *CandidateNode {
	if node == nil {
		return nil
	}
	if root, seen := c.roots[node]; seen {
		return root
	}
	root := c.outermost(node.Parent)
	if root == nil && c.selected[node] == checkAnchorBindings {
		root = node
	}
	c.roots[node] = root
	return root
}

func (c *sortKeyCache) indexIfNeeded(root *CandidateNode) {
	if _, indexed := c.spans[root]; indexed {
		return
	}
	if c.spans == nil {
		c.spans = make(map[*CandidateNode]sortKeySpan)
		c.names = make(map[string]*sortKeyPositions)
	}
	c.spans[root] = sortKeySpan{} // Remember even an anchor-free enclosing root.
	c.index(root)
}

// A merge with an unresolved or nonempty local source keeps its input order.
func (c *sortKeyCache) orderAnchoredKeys(node *CandidateNode, order []int) bool {
	entries := make([]sortKeyEntry, len(order))
	largest, largestSize, total := 0, 0, 0
	for i := range entries {
		e := &entries[i]
		e.index, e.key, e.value = i, node.Content[2*i], node.Content[2*i+1]
		key, value := c.spans[e.key], c.spans[e.value]
		size := key.end - key.start + value.end - value.start
		total += size
		if size > largestSize {
			largest, largestSize = i, size
		}
	}

	// On a deeply nested map most tokens can belong to one entry. Only names
	// in the other entries can impose an ordering across the two sides.
	var shared map[string]bool
	if largestSize > total-largestSize {
		shared = make(map[string]bool)
		for i := range entries {
			if i == largest {
				continue
			}
			for _, child := range [2]*CandidateNode{entries[i].key, entries[i].value} {
				s := c.spans[child]
				for _, token := range c.tokens[s.start:s.end] {
					if token.Kind == AliasNode {
						shared[token.Value] = true
					} else {
						shared[token.Anchor] = true
					}
				}
			}
		}
	}
	last := make(map[string]sortKeyBinding)
	for i := range entries {
		var names map[string]bool
		if i == largest {
			names = shared
		}
		c.entryTokens(&entries[i], names, last)
	}
	if mergeKeyOrder(node.Content, entries) == keepKeyOrder {
		return false
	}
	if preservesAnchorBindings(entries, order, last) {
		return true
	}
	constrainKeyOrder(entries)
	// Filtering alphabetical order gives a valid initial min-heap.
	ready := make(readySortKeys, 0, len(entries))
	for _, i := range order {
		if entries[i].indegree == 0 {
			ready = append(ready, &entries[i])
		}
	}
	for i := range order {
		e := heap.Pop(&ready).(*sortKeyEntry)
		order[i] = e.index
		for _, next := range e.next {
			next.indegree--
			if next.indegree == 0 {
				heap.Push(&ready, next)
			}
		}
	}
	return true
}

func preservesAnchorBindings(entries []sortKeyEntry, order []int, last map[string]sortKeyBinding) bool {
	active := make(map[string]sortKeyBinding, len(last))
	for _, i := range order {
		for _, event := range entries[i].events {
			if event.node.Kind != AliasNode {
				active[event.node.Anchor] = event.source
			} else if active[event.node.Value] != event.source {
				return false
			}
		}
	}
	// An alias after the selected map can still see its final declaration.
	for name, target := range last {
		if active[name] != target {
			return false
		}
	}
	return true
}

func constrainKeyOrder(entries []sortKeyEntry) {
	type lifetime struct {
		writer  *sortKeyEntry
		readers []*sortKeyEntry
	}
	names := make(map[string]*lifetime)
	keys := make(map[string]*sortKeyEntry)
	for i := range entries {
		e := &entries[i]
		e.after(keys[e.key.Value])
		keys[e.key.Value] = e
		for _, event := range e.events {
			name := event.node.Anchor
			if event.node.Kind == AliasNode {
				name = event.node.Value
			}
			l := names[name]
			if l == nil {
				l = &lifetime{}
				names[name] = l
			}
			// In the fallback, preserve the input order of declarations of the same name.
			e.after(l.writer)
			if event.node.Kind != AliasNode {
				// No alias may cross the next declaration of the same name.
				for _, reader := range l.readers {
					e.after(reader)
				}
				l.writer, l.readers = e, l.readers[:0]
			} else if e != l.writer && (len(l.readers) == 0 || l.readers[len(l.readers)-1] != e) {
				l.readers = append(l.readers, e)
			}
		}
	}
}

// A tag set by an expression can still have its full URI before YAML emission.
func isSortMergeKey(key *CandidateNode) bool {
	return key.Tag == "!!merge" || key.Tag == "tag:yaml.org,2002:merge"
}

// Both merge modes can depend on the order of alias keys and differently
// spelled merge tags. Legacy expansion can also depend on ordinary key positions.
func mergeKeyOrder(content []*CandidateNode, entries []sortKeyEntry) sortKeyOrder {
	order := alphabeticalKeyOrder
	for i := 0; i < len(content); i += 2 {
		key, source := content[i], content[i+1]
		if key.Kind == AliasNode || (isSortMergeKey(key) && key.Value != "<<") {
			return keepKeyOrder
		}
		if ConfiguredYamlPreferences.FixMergeAnchorToSpec || key.Value != "<<" {
			continue
		}
		if source.Kind == SequenceNode && len(source.Content) == 1 {
			source = source.Content[0]
		}
		if source.Kind == AliasNode {
			if source.Alias == nil || len(source.Alias.Content) != 0 {
				return keepKeyOrder
			}
			if entries == nil {
				order = checkAnchorBindings
				continue
			}
			source = entries[i/2].mergeSource
			if source == nil {
				return keepKeyOrder
			}
		}
		if len(source.Content) > 0 {
			return keepKeyOrder
		}
	}
	return order
}
