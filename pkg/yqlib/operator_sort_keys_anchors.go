package yqlib

import (
	"container/heap"
	"container/list"
	"slices"
	"strings"
)

func sortKeysWithAnchors(d *dataTreeNavigator, context Context, selector *ExpressionNode) (Context, error) {
	if selector == nil || selector.Operation.OperationType == selfReferenceOpType {
		sortAnchorMatches(context.MatchingNodes)
		return context, nil
	}

	// Literal field lookups and order-independent filters select the same nodes
	// before and after a sort. Group their actual results so overlapping maps share
	// an index in either traversal order. Other selectors can observe or edit them.
	var pending list.List
	var guards sortSelectionGuards
	canGroup := context.MatchingNodes.Len() > 1 && guards.collect(selector, true)
	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		input := el.Value.(*CandidateNode)
		group := canGroup && guards.allow(input)
		if !group && pending.Len() != 0 {
			// This lookup can observe or mutate an earlier match.
			sortAnchorMatches(&pending)
			pending.Init()
		}
		result, err := d.GetMatchingNodes(context.SingleReadonlyChildContext(input), selector)
		if err != nil {
			sortAnchorMatches(&pending) // An error on a later input still leaves earlier maps sorted.
			return Context{}, err
		}
		if group {
			pending.PushBackList(result.MatchingNodes)
		} else {
			sortAnchorMatches(result.MatchingNodes)
		}
	}
	sortAnchorMatches(&pending)
	return context, nil
}

// Every guard is a literal field path relative to the current input. A pipe
// with an unknown intermediate cannot establish the shape for a bracket lookup.
type sortSelectionGuards []sortFieldPath

func (g sortSelectionGuards) allow(input *CandidateNode) bool {
	for _, path := range g {
		if !path.readOnlyOn(input) {
			return false
		}
	}
	return true
}

func (g *sortSelectionGuards) collect(expr *ExpressionNode, fromInput bool) bool {
	if expr == nil {
		return true
	}
	switch expr.Operation.OperationType {
	case selfReferenceOpType, valueOpType, getKindOpType, getTagOpType, notOpType:
		return true
	case stringInterpolationOpType:
		return !strings.Contains(expr.Operation.StringValue, `\(`)
	case traversePathOpType, traverseArrayOpType, pipeOpType, shortPipeOpType:
		var path sortFieldPath
		if path.read(expr) {
			if path.checkInput {
				if !fromInput {
					return false
				}
				*g = append(*g, path)
			}
			return true
		}
		if expr.Operation.OperationType == pipeOpType || expr.Operation.OperationType == shortPipeOpType {
			return g.collect(expr.LHS, fromInput) && g.collect(expr.RHS, false)
		}
		return false
	case selectOpType, equalsOpType, notEqualsOpType, hasOpType, andOpType, orOpType:
		return g.collect(expr.LHS, fromInput) && g.collect(expr.RHS, fromInput)
	default:
		return false
	}
}

// An exact field path may mix dotted and bracket syntax. Brackets can change
// nulls into collections, and numeric lookups can pad arrays even in a read-only context.
type sortFieldPath struct {
	fields     []string
	checkInput bool
}

func (p *sortFieldPath) read(expr *ExpressionNode) bool {
	if expr == nil {
		return false
	}
	op := expr.Operation
	switch op.OperationType {
	case selfReferenceOpType:
		return true
	case pipeOpType, shortPipeOpType:
		return p.read(expr.LHS) && p.read(expr.RHS)
	case traverseArrayOpType:
		if !p.read(expr.LHS) || expr.RHS == nil || expr.RHS.Operation.OperationType != collectOpType || expr.RHS.RHS == nil {
			return false
		}
		op = expr.RHS.RHS.Operation
		if op.OperationType != stringInterpolationOpType || strings.Contains(op.StringValue, `\`) {
			return false
		}
		p.checkInput = true
	case traversePathOpType:
		if _, err := parseInt(op.StringValue); err == nil {
			p.checkInput = true
		}
	default:
		return false
	}
	p.fields = append(p.fields, op.StringValue)
	return !strings.ContainsAny(op.StringValue, "*?")
}

func (p *sortFieldPath) readOnlyOn(node *CandidateNode) bool {
	for step, field := range p.fields {
		if node.Kind == AliasNode && node.Alias != nil {
			node = node.Alias
		}
		if node.Tag == "!!null" || node.Kind == SequenceNode || node.Kind == AliasNode {
			return false
		}
		// Looking up a field on an ordinary scalar or a missing key produces no matches.
		if node.Kind != MappingNode || step+1 == len(p.fields) {
			break
		}
		var child *CandidateNode
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if isSortMergeKey(key) {
				return false
			}
			if key.Value == field {
				if child != nil {
					return false
				}
				child = node.Content[i+1]
			}
		}
		if child == nil {
			break
		}
		node = child
	}
	return true
}

type sortKeyOrder uint8

const (
	keepKeyOrder sortKeyOrder = iota
	alphabeticalKeyOrder
	anchorKeyOrder
)

func keyOrderFor(node *CandidateNode, presence map[*CandidateNode]bool) sortKeyOrder {
	if node.Kind != MappingNode || keysInOrder(node.Content) {
		return keepKeyOrder
	}
	merge := mergeKeyOrder(node.Content, nil)
	if merge == keepKeyOrder {
		return keepKeyOrder
	}
	if multiplePairsHaveAnchors(node.Content, presence) {
		return anchorKeyOrder
	}
	if merge == anchorKeyOrder {
		return keepKeyOrder // An alias to a merge source cannot be verified locally.
	}
	return alphabeticalKeyOrder
}

func sortAnchorMatches(matches *list.List) {
	var cache sortKeyCache
	if matches.Len() <= 1 {
		if el := matches.Front(); el != nil {
			node := el.Value.(*CandidateNode)
			if order := keyOrderFor(node, nil); order != keepKeyOrder {
				cache.sortMap(node, order == anchorKeyOrder)
			}
		}
		return
	}

	cache.selected = make(map[*CandidateNode]sortKeyOrder)
	cache.roots = make(map[*CandidateNode]*CandidateNode)
	presence := make(map[*CandidateNode]bool)
	var targets []*CandidateNode
	for el := matches.Front(); el != nil; el = el.Next() {
		node := el.Value.(*CandidateNode)
		if _, seen := cache.selected[node]; !seen && node.Kind == MappingNode {
			order := keyOrderFor(node, presence)
			cache.selected[node] = order
			if order != keepKeyOrder {
				targets = append(targets, node)
			}
		}
	}
	// Several aliases can select one physical map. Sort it once in encounter order.
	for _, node := range targets {
		cache.sortMap(node, cache.selected[node] == anchorKeyOrder)
	}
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
	if root == nil && c.selected[node] == anchorKeyOrder {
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
				order = anchorKeyOrder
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
