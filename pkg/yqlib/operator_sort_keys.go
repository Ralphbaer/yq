package yqlib

import (
	"container/heap"
	"slices"
	"strings"
)

func sortKeysOperator(d *dataTreeNavigator, context Context, expressionNode *ExpressionNode) (Context, error) {

	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		candidate := el.Value.(*CandidateNode)
		rhs, err := d.GetMatchingNodes(context.SingleReadonlyChildContext(candidate), expressionNode.RHS)
		if err != nil {
			return Context{}, err
		}

		var anchors map[*CandidateNode]bool
		if rhs.MatchingNodes.Len() > 1 {
			anchors = make(map[*CandidateNode]bool)
		}
		for childEl := rhs.MatchingNodes.Front(); childEl != nil; childEl = childEl.Next() {
			node := childEl.Value.(*CandidateNode)
			if node.Kind == MappingNode {
				sortKeys(node, anchors)
			}
		}

	}
	return context, nil
}

func sortKeys(node *CandidateNode, anchors map[*CandidateNode]bool) {
	content := node.Content
	n := len(content) / 2
	sorted := true
	for i := 1; i < n && sorted; i++ {
		sorted = content[2*i-2].Value <= content[2*i].Value
	}
	if sorted {
		return
	}

	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return strings.Compare(content[2*i].Value, content[2*j].Value) })
	if multiplePairsHaveAnchors(content, anchors) {
		orderAnchoredKeys(content, order, anchors)
	}

	// Move each key with its own value, including keys of different types
	// that have the same string representation.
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
	if len(node.Content) == 0 {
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

func (e *sortKeyEntry) collect(node *CandidateNode, cache map[*CandidateNode]bool, active map[string]sortKeyBinding) {
	if node.Kind == AliasNode {
		e.events = append(e.events, keyAnchorEvent{node, active[node.Value]})
		return
	}
	if node.Anchor != "" {
		source := sortKeyBinding{e, node}
		active[node.Anchor] = source
		e.events = append(e.events, keyAnchorEvent{node, source})
	}
	if found, visited := cache[node]; visited && !found {
		return
	}
	for _, child := range node.Content {
		e.collect(child, cache, active)
	}
}

type sortKeyEntry struct {
	index      int
	key, value *CandidateNode
	events     []keyAnchorEvent
	next       []*sortKeyEntry
	indegree   int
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

func orderAnchoredKeys(content []*CandidateNode, order []int, cache map[*CandidateNode]bool) {
	entries := make([]sortKeyEntry, len(order))
	last := make(map[string]sortKeyBinding)
	for i := range entries {
		e := &entries[i]
		e.index, e.key, e.value = i, content[2*i], content[2*i+1]
		e.collect(e.key, cache, last)
		e.collect(e.value, cache, last)
	}
	if preservesAnchorBindings(entries, order, last) {
		return
	}
	constrainKeyOrder(entries)
	if !ConfiguredYamlPreferences.FixMergeAnchorToSpec {
		constrainMergeKeys(entries)
	}
	ready := make(readySortKeys, 0, len(entries))
	for i := range entries {
		if entries[i].indegree == 0 {
			heap.Push(&ready, &entries[i])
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

// In legacy merge mode a later << can override an explicit key. When an
// alphabetical sort would break an alias, retain the input precedence for
// keys supplied by a merge. An inherited or nested source can supply any key.
func constrainMergeKeys(entries []sortKeyEntry) {
	for i := range entries {
		merge := &entries[i]
		if merge.key.Tag != "!!merge" {
			continue
		}
		source := merge.value
		if source.Kind == AliasNode {
			source = merge.events[len(merge.events)-1].source.node
		}
		var supplied map[string]bool
		if source != nil && source.Kind == MappingNode {
			supplied = make(map[string]bool, len(source.Content)/2)
			for j := 0; j < len(source.Content); j += 2 {
				key := source.Content[j]
				if key.Tag == "!!merge" {
					supplied = nil
					break
				}
				supplied[key.Value] = true
			}
		}
		for j := range entries {
			other := &entries[j]
			if supplied != nil && other.key.Tag != "!!merge" && !supplied[other.key.Value] {
				continue
			}
			if j < i {
				merge.after(other)
			} else {
				other.after(merge)
			}
		}
	}
}
