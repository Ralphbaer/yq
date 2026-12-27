package yqlib

import (
	"container/heap"
	"container/list"
	"slices"
	"strings"
)

// SortKeysStrict keeps textual key order even when it changes a YAML alias binding.
var SortKeysStrict bool

func sortKeysOperator(d *dataTreeNavigator, context Context, expressionNode *ExpressionNode) (Context, error) {
	if expressionNode.RHS == nil || expressionNode.RHS.Operation.OperationType == selfReferenceOpType {
		d.sortMatchingKeys(context.MatchingNodes)
		return context, nil
	}
	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		candidate := el.Value.(*CandidateNode)
		rhs, err := d.GetMatchingNodes(context.SingleReadonlyChildContext(candidate), expressionNode.RHS)
		if err != nil {
			return Context{}, err
		}
		// Each selector can observe the effect of sorting the preceding input.
		d.sortMatchingKeys(rhs.MatchingNodes)
	}
	return context, nil
}

func (d *dataTreeNavigator) sortMatchingKeys(matches *list.List) {
	var cache sortKeyCache
	if !SortKeysStrict && matches.Len() > 1 {
		cache.presence = make(map[*CandidateNode]bool)
		cache.selected = make(map[*CandidateNode]bool)
		cache.roots = make(map[*CandidateNode]*CandidateNode)
		for match := matches.Front(); match != nil; match = match.Next() {
			node := match.Value.(*CandidateNode)
			if _, seen := cache.selected[node]; !seen && node.Kind == MappingNode {
				cache.selected[node] = !keysInOrder(node.Content) && multiplePairsHaveAnchors(node.Content, cache.presence)
			}
		}
	}
	for el := matches.Front(); el != nil; el = el.Next() {
		node := el.Value.(*CandidateNode)
		if node.Kind == MappingNode && sortKeys(node, &cache) {
			d.sortKeyOrderWarning.Do(func() {
				log.Warning("sort_keys preserved YAML anchor order. Use --yaml-sort-keys-strict for strict alphabetical order.")
			})
		}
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

func sortKeys(node *CandidateNode, cache *sortKeyCache) bool {
	content := node.Content
	if keysInOrder(content) {
		return false
	}

	order := make([]int, len(content)/2)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return strings.Compare(content[2*i].Value, content[2*j].Value) })
	needsIndex := cache.selected[node]
	if cache.selected == nil && !SortKeysStrict {
		needsIndex = multiplePairsHaveAnchors(content, nil)
	}
	changedOrder := needsIndex && cache.orderAnchoredKeys(node, order)

	// Move each key with its own value, including keys of different types
	// that have the same string representation.
	node.Content = make([]*CandidateNode, len(content))
	for i, source := range order {
		copy(node.Content[2*i:2*i+2], content[2*source:2*source+2])
	}
	return changedOrder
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
	presence    map[*CandidateNode]bool
	selected    map[*CandidateNode]bool
	roots       map[*CandidateNode]*CandidateNode
	tokens      []*CandidateNode
	spans       map[*CandidateNode]sortKeySpan
	names       map[string]*sortKeyPositions
	mergeFields map[*CandidateNode]map[string]bool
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
	if root == nil && c.selected[node] {
		root = node
	}
	c.roots[node] = root
	return root
}

func (c *sortKeyCache) orderAnchoredKeys(node *CandidateNode, order []int) bool {
	if _, exists := c.spans[node]; !exists {
		if c.spans == nil {
			c.spans = make(map[*CandidateNode]sortKeySpan)
			c.names = make(map[string]*sortKeyPositions)
		}
		// A selector can list children before their parents. Index the
		// outermost selected map that also needs anchor-aware sorting.
		root := node
		if c.selected != nil {
			root = c.outermost(node)
		}
		if _, indexed := c.spans[root]; !indexed {
			c.index(root)
		}
		if _, indexed := c.spans[node]; !indexed && root != node {
			// Parent links on constructed values need not describe their physical contents.
			c.index(node)
		}
	}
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
	if preservesAnchorBindings(entries, order, last) {
		return false
	}
	constrainKeyOrder(entries)
	if !ConfiguredYamlPreferences.FixMergeAnchorToSpec {
		c.constrainMergeKeys(entries)
	}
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

// Legacy explode recognises even a quoted <<, while traversal checks its tag.
func sortKeyMayMerge(key *CandidateNode) bool {
	return key.Tag == "!!merge" || key.Value == "<<"
}

// Reordering a source map does not change which explicit keys it supplies.
func (c *sortKeyCache) suppliedMergeKeys(source *CandidateNode) map[string]bool {
	if fields, known := c.mergeFields[source]; known {
		return fields
	}
	fields := make(map[string]bool, len(source.Content)/2)
	for i := 0; i < len(source.Content); i += 2 {
		key := source.Content[i]
		if key.Kind != ScalarNode || sortKeyMayMerge(key) {
			fields = nil
			break
		}
		fields[key.Value] = true
	}
	if c.mergeFields == nil {
		c.mergeFields = make(map[*CandidateNode]map[string]bool)
	}
	c.mergeFields[source] = fields
	return fields
}

// In legacy merge mode a later << can override an explicit key. When an
// alphabetical sort would break an alias, retain the input precedence for
// keys supplied by a merge. An inherited or nested source can supply any key.
func (c *sortKeyCache) constrainMergeKeys(entries []sortKeyEntry) {
	var merges []int
	for i := range entries {
		if sortKeyMayMerge(entries[i].key) {
			merges = append(merges, i)
		}
	}
	for k, mergeIndex := range merges {
		start, end := 0, len(entries)
		// With multiple physical merge keys, keep the order across adjacent
		// merges. Each explicit entry belongs to at most two such intervals.
		if k > 0 {
			start = merges[k-1]
		}
		if k+1 < len(merges) {
			end = merges[k+1]
		}
		merge := &entries[mergeIndex]
		source := merge.value
		if source.Kind == SequenceNode && len(source.Content) == 1 {
			source = source.Content[0]
		}
		if source.Kind == AliasNode {
			source = merge.mergeSource
		}
		// Legacy expansion of a merge sequence depends on physical positions
		// elsewhere in the map. A source outside the map can be a sequence too.
		sequence := merge.value.Kind == SequenceNode
		if source == nil || (len(source.Content) > 0 && (sequence || source.Kind == SequenceNode)) {
			for j := 1; j < len(entries); j++ {
				entries[j].after(&entries[j-1])
			}
			return
		}
		var supplied map[string]bool
		if len(merges) == 1 {
			switch source.Kind {
			case MappingNode:
				supplied = c.suppliedMergeKeys(source)
			case ScalarNode, SequenceNode:
				supplied = map[string]bool{} // Scalar values and empty sequences supply no keys.
			}
		}
		for j := start; j < end; j++ {
			other := &entries[j]
			if supplied != nil && other.key.Kind == ScalarNode && !sortKeyMayMerge(other.key) && !supplied[other.key.Value] {
				continue
			}
			if j < mergeIndex {
				merge.after(other)
			} else {
				other.after(merge)
			}
		}
	}
}
