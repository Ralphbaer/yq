package yqlib

import (
	"container/heap"
	"container/list"
	"slices"
	"strings"
)

func sortKeysWithAnchors(d *dataTreeNavigator, context Context, selector *ExpressionNode) (Context, error) {
	batch := sortMapBatch{cache: sortKeyCache{fixMergeAnchorToSpec: d.prefs.fixMergeAnchorToSpec}}
	if selector == nil || selector.Operation.OperationType == selfReferenceOpType {
		batch.add(context.MatchingNodes)
		batch.sort(false)
		return context, nil
	}

	selection := context
	reuse := context.MatchingNodes.Len() > 1 && canReuseKeySorts(selector)
	if reuse {
		selection.activeKeySort = &batch
	}
	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		input := el.Value.(*CandidateNode)
		result, err := d.GetMatchingNodes(selection.SingleReadonlyChildContext(input), selector)
		if err != nil {
			return Context{}, err
		}
		batch.add(result.MatchingNodes)
		batch.sort(reuse)
	}
	return context, nil
}

type sortSelection uint8

const (
	mayMutateSortTargets sortSelection = iota
	temporarySortTargets
	existingSortTargets
)

// Only retain maps that a later input can select again. For example, keys[]
// returns copies, while select(keys[]) returns the original input nodes.
func canReuseKeySorts(expr *ExpressionNode) bool {
	return classifySortSelection(expr, existingSortTargets) == existingSortTargets
}

func classifySortSelection(expr *ExpressionNode, input sortSelection) sortSelection {
	if expr == nil || input == mayMutateSortTargets {
		return input
	}
	op := expr.Operation
	switch op.OperationType {
	case emptyOpType, getVariableOpType:
		return existingSortTargets
	case selfReferenceOpType, traversePathOpType, recursiveDescentOpType, getKeyOpType, getParentOpType:
		return input
	case valueOpType, keysOpType, lengthOpType, notOpType, isKeyOpType, getPathOpType, getKindOpType,
		getTagOpType, getStyleOpType, getCommentOpType, getAnchorOpType, getAliasOpType, getDocumentIndexOpType,
		getFilenameOpType, getFileIndexOpType, lineOpType, columnOpType:
		return temporarySortTargets
	case pipeOpType, shortPipeOpType:
		return classifySortSelection(expr.RHS, classifySortSelection(expr.LHS, input))
	case unionOpType, alternativeOpType:
		// Either operand can supply the result.
		return min(classifySortSelection(expr.LHS, input), classifySortSelection(expr.RHS, input))
	case selectOpType:
		if classifySortSelection(expr.RHS, input) != mayMutateSortTargets {
			return input
		}
	case hasOpType, testOpType, equalsOpType, notEqualsOpType, compareOpType, andOpType, orOpType, blockOpType:
		if classifySortSelection(expr.LHS, input) != mayMutateSortTargets && classifySortSelection(expr.RHS, input) != mayMutateSortTargets {
			return temporarySortTargets
		}
	case stringInterpolationOpType:
		if !strings.Contains(op.StringValue, `\(`) {
			return temporarySortTargets
		}
	case traverseArrayOpType:
		if expr.RHS != nil && expr.RHS.Operation.OperationType == collectOpType &&
			classifySortSelection(expr.RHS.RHS, input) != mayMutateSortTargets {
			return classifySortSelection(expr.LHS, input)
		}
	}
	return mayMutateSortTargets
}

type sortKeyOrder uint8

const (
	keepKeyOrder sortKeyOrder = iota
	alphabeticalKeyOrder
	checkAnchorBindings
)

func (c *sortKeyCache) keyOrderFor(node *CandidateNode) sortKeyOrder {
	if keysInOrder(node.Content) {
		return keepKeyOrder
	}
	merge := c.mergeKeyOrder(node.Content, nil)
	if merge == keepKeyOrder {
		return keepKeyOrder
	}
	if c.anchorPresence == nil && (c.selected != nil || c.extendOnOverlap) {
		c.anchorPresence = make(map[*CandidateNode]bool)
	}
	if multiplePairsHaveAnchors(node.Content, c.anchorPresence) {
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
	cache     sortKeyCache
	maps      []*CandidateNode
	selected  map[*CandidateNode]sortKeyOrder
	completed map[*CandidateNode]bool
}

func (b *sortMapBatch) contains(node *CandidateNode) bool {
	if len(b.maps) > 0 && b.maps[0] == node {
		return true
	}
	_, seen := b.selected[node]
	return seen
}

func (b *sortMapBatch) add(matches *list.List) {
	for el := matches.Front(); el != nil; el = el.Next() {
		node := el.Value.(*CandidateNode)
		if node.Kind != MappingNode || b.completed[node] || b.contains(node) {
			continue
		}
		if len(b.maps) != 0 {
			if b.selected == nil {
				b.selected = make(map[*CandidateNode]sortKeyOrder)
			}
			b.selected[node] = keepKeyOrder
		}
		b.maps = append(b.maps, node)
	}
}

func (b *sortMapBatch) invalidate() {
	if b != nil {
		*b = sortMapBatch{cache: sortKeyCache{fixMergeAnchorToSpec: b.cache.fixMergeAnchorToSpec}}
	}
}

func (b *sortMapBatch) sort(reuse bool) {
	if len(b.maps) == 0 {
		return
	}
	if reuse {
		if b.completed == nil {
			b.completed = make(map[*CandidateNode]bool, len(b.maps))
		}
		for _, node := range b.maps {
			b.completed[node] = true
		}
	}
	cache := &b.cache
	cache.selected = b.selected
	cache.extendOnOverlap = reuse
	cache.roots = nil
	if cache.selected != nil {
		if !reuse || len(cache.spans) == 0 {
			cache.roots = make(map[*CandidateNode]*CandidateNode)
		}
		for _, node := range b.maps {
			cache.selected[node] = cache.keyOrderFor(node)
		}
	}
	for _, node := range b.maps {
		order := cache.selected[node]
		if cache.selected == nil {
			order = cache.keyOrderFor(node)
		}
		if order != keepKeyOrder {
			cache.sortMap(node, order == checkAnchorBindings)
		}
	}
	b.maps = nil
	b.selected = nil
	if !reuse {
		b.invalidate()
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
			if c.roots != nil {
				c.indexIfNeeded(c.outermost(node))
			}
			// References reached via aliases or constructed values can lie outside root.
			c.indexIfNeeded(node)
		}
		if !c.orderAnchoredKeys(node, order) || slices.IsSorted(order) {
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

func sortAnchorName(node *CandidateNode) string {
	if node.Kind == AliasNode {
		return node.Value
	}
	return node.Anchor
}

type keyAnchorEvent struct {
	node   *CandidateNode
	source sortKeyBinding
}

func (e *sortKeyEntry) record(node *CandidateNode, active map[string]sortKeyBinding) {
	if node.Kind == AliasNode {
		source := active[node.Value]
		e.events = append(e.events, keyAnchorEvent{node, source})
		if e.key.Value == "<<" && (node == e.value || (e.value.Kind == SequenceNode && len(e.value.Content) == 1 && node == e.value.Content[0])) {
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
	fixMergeAnchorToSpec bool
	extendOnOverlap      bool
	indexedTokens        int
	anchorPresence       map[*CandidateNode]bool
	selected             map[*CandidateNode]sortKeyOrder
	roots                map[*CandidateNode]*CandidateNode
	tokens               []*CandidateNode
	spans                map[*CandidateNode]sortKeySpan
	names                map[string]*sortKeyPositions
}

type sortKeyPositions struct{ all, declarations []int }

func (c *sortKeyCache) index(node *CandidateNode, overlaps *bool) int {
	start := len(c.tokens)
	size := 1
	if node.Kind == AliasNode || node.Anchor != "" {
		c.tokens = append(c.tokens, node)
	}
	if node.CanVisitValues() {
		for _, child := range node.Content {
			size += c.index(child, overlaps)
		}
	}
	if len(c.tokens) != start {
		if overlaps != nil && !*overlaps {
			_, *overlaps = c.spans[node]
		}
		c.spans[node] = sortKeySpan{start, len(c.tokens)}
	}
	return size
}

// An unbalanced subtree needs positions by name. Flat maps use emission order directly.
func (c *sortKeyCache) ensurePositions() {
	if c.names == nil {
		c.names = make(map[string]*sortKeyPositions)
	}
	for pos := c.indexedTokens; pos < len(c.tokens); pos++ {
		node := c.tokens[pos]
		name := sortAnchorName(node)
		positions := c.names[name]
		if positions == nil {
			positions = &sortKeyPositions{}
			c.names[name] = positions
		}
		positions.all = append(positions.all, pos)
		if node.Kind != AliasNode {
			positions.declarations = append(positions.declarations, pos)
		}
	}
	c.indexedTokens = len(c.tokens)
}

// A nil filter records every token. An empty filter means no other pair shares a name.
func (c *sortKeyCache) entryTokens(e *sortKeyEntry, names map[string]bool, active map[string]sortKeyBinding) {
	if len(names) > 0 {
		c.ensurePositions()
	}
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
	}
	var overlap bool
	var detectOverlap *bool
	if c.extendOnOverlap && len(c.spans) != 0 {
		detectOverlap = &overlap
	}
	size := c.index(root, detectOverlap)
	if overlap {
		// Child-first selections can otherwise rebuild the entire index for each parent.
		// Include at most one more subtree's worth of nodes above this observed overlap.
		if enclosing := enclosingSortRoot(root, size); enclosing != root {
			c.index(enclosing, nil)
		}
	}
}

func enclosingSortRoot(root *CandidateNode, budget int) *CandidateNode {
	for parent := root.Parent; parent != nil && budget > 0; parent = root.Parent {
		if !parent.CanVisitValues() || len(parent.Content) > budget {
			break
		}
		budget-- // the parent itself
		found := false
		for _, sibling := range parent.Content {
			if sibling == root && !found {
				found = true
				continue
			}
			budget = remainingSortBudget(sibling, budget)
			if budget < 0 {
				return root
			}
		}
		if !found { // Detached nodes can still refer to a former parent.
			break
		}
		root = parent
	}
	return root
}

func remainingSortBudget(node *CandidateNode, budget int) int {
	budget--
	if budget < 0 || !node.CanVisitValues() {
		return budget
	}
	if len(node.Content) > budget {
		return -1
	}
	for _, child := range node.Content {
		budget = remainingSortBudget(child, budget)
		if budget < 0 {
			break
		}
	}
	return budget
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
	var namesInOtherEntries map[string]bool
	if largestSize > total-largestSize {
		namesInOtherEntries = make(map[string]bool)
		for i := range entries {
			if i == largest {
				continue
			}
			for _, child := range [2]*CandidateNode{entries[i].key, entries[i].value} {
				s := c.spans[child]
				for _, token := range c.tokens[s.start:s.end] {
					namesInOtherEntries[sortAnchorName(token)] = true
				}
			}
		}
	}
	last := make(map[string]sortKeyBinding)
	for i := range entries {
		var names map[string]bool
		if i == largest {
			names = namesInOtherEntries
		}
		c.entryTokens(&entries[i], names, last)
	}
	if c.mergeKeyOrder(node.Content, entries) == keepKeyOrder {
		return false
	}
	if preservesAnchorBindings(entries, order, last) {
		return true
	}
	constrainAnchorOrder(entries)
	// Equal spellings are adjacent in stable input order. The ready entries
	// are already in alphabetical order, which is a valid initial min-heap.
	ready := make(readySortKeys, 0, len(entries))
	var previous *sortKeyEntry
	for _, i := range order {
		entry := &entries[i]
		if previous != nil && previous.key.Value == entry.key.Value {
			entry.after(previous)
		}
		if entry.indegree == 0 {
			ready = append(ready, entry)
		}
		previous = entry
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

func constrainAnchorOrder(entries []sortKeyEntry) {
	type lifetime struct {
		writer  *sortKeyEntry
		readers []*sortKeyEntry
	}
	names := make(map[string]*lifetime)
	for i := range entries {
		e := &entries[i]
		for _, event := range e.events {
			name := sortAnchorName(event.node)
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
// A nil entries slice requests classification before local declarations are available.
func (c *sortKeyCache) mergeKeyOrder(content []*CandidateNode, entries []sortKeyEntry) sortKeyOrder {
	order := alphabeticalKeyOrder
	for i := 0; i < len(content); i += 2 {
		key, source := content[i], content[i+1]
		if key.Kind == AliasNode || (isSortMergeKey(key) && key.Value != "<<") {
			return keepKeyOrder
		}
		if key.Value != "<<" || c.fixMergeAnchorToSpec {
			continue
		}
		if source.Kind == SequenceNode && len(source.Content) == 1 {
			source = source.Content[0]
		}
		if source.Kind == AliasNode {
			// Assigned aliases may have only a name. Resolve that name in the local event stream below.
			if source.Alias != nil && len(source.Alias.Content) != 0 {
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
