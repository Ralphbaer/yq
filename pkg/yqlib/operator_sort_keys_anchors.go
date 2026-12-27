package yqlib

import (
	"container/heap"
	"maps"
	"slices"
	"sort"
	"strings"
)

func sortKeysPreserveAnchorsOperator(d *dataTreeNavigator, context Context, expr *ExpressionNode) (Context, error) {
	sorter := anchorSorter{index: make(map[*CandidateNode]*mapAnchors)}
	if expr.RHS == nil || expr.RHS.Operation.OperationType == selfReferenceOpType {
		sorter.sortMatches(context)
		return context, nil
	}
	reuse := context.MatchingNodes.Len() > 1 && selectsExistingMaps(expr.RHS, false)
	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		input := el.Value.(*CandidateNode)
		matches, err := d.GetMatchingNodes(context.SingleReadonlyChildContext(input), expr.RHS)
		if err != nil {
			return Context{}, err
		}
		sorter.lookAhead = reuse && el.Next() != nil && len(sorter.index) != 0
		sorter.sortMatches(matches)
		if !reuse && el.Next() != nil {
			clear(sorter.index)
		}
	}
	return context, nil
}

// Register the complete selection before scanning a parent. The same map
// can appear through multiple paths, or both before and after its children.
func (s anchorSorter) sortMatches(matches Context) {
	var targets []*CandidateNode
	for match := matches.MatchingNodes.Front(); match != nil; match = match.Next() {
		node := match.Value.(*CandidateNode)
		if node.Kind == MappingNode && len(node.Content) >= 4 {
			state := s.state(node)
			if !state.selected {
				state.selected = true
				targets = append(targets, node)
			}
		}
	}
	for _, node := range targets {
		s.sort(node)
	}
}

// Only share the index across inputs when the selector returns existing
// nodes and leaves their anchor events intact. In a predicate, temporary
// values (e.g. keys) are discarded. A projection like keys[] copies nodes.
func selectsExistingMaps(expr *ExpressionNode, predicate bool) bool {
	if expr == nil {
		return true
	}
	switch expr.Operation.OperationType {
	case emptyOpType, selfReferenceOpType, traversePathOpType, getParentOpType, getKeyOpType, getVariableOpType, recursiveDescentOpType:
		return true
	case expressionOpType:
		// Built-in shorthands such as root use the normal expression parser.
		expanded, err := ExpressionParser.ParseExpression(expr.Operation.Preferences.(expressionOpPreferences).expression)
		return err == nil && selectsExistingMaps(expanded, predicate)
	case selectOpType, firstOpType:
		return selectsExistingMaps(expr.RHS, true)
	case ifThenOpType:
		return selectsExistingMaps(expr.LHS, true) && selectsExistingMaps(expr.RHS, predicate)
	case pipeOpType, shortPipeOpType, unionOpType, alternativeOpType, ifElseOpType:
		return selectsExistingMaps(expr.LHS, predicate) && selectsExistingMaps(expr.RHS, predicate)
	case traverseArrayOpType:
		// Array padding adds unanchored nulls without changing existing bindings.
		return expr.RHS != nil && expr.RHS.Operation.OperationType == collectOpType &&
			selectsExistingMaps(expr.LHS, predicate) && selectsExistingMaps(expr.RHS.RHS, true)
	case valueOpType:
		value := expr.Operation.CandidateNode
		return predicate || (value != nil && value.Kind == ScalarNode && value.Key == nil)
	case multiplyOpType:
		// Multiplication can also merge maps. Only recognise a scalar literal.
		return predicate && expr.RHS.Operation.OperationType == valueOpType &&
			selectsExistingMaps(expr.RHS, false) && selectsExistingMaps(expr.LHS, true)
	case collectOpType, hasOpType, containsOpType, anyOpType, allOpType, anyConditionOpType, allConditionOpType,
		testOpType, matchOpType, captureOpType, startsWithOpType, endsWithOpType, joinStringOpType, splitStringOpType,
		blockOpType, equalsOpType, notEqualsOpType, compareOpType, andOpType, orOpType, subStringOpType,
		addOpType, subtractOpType, divideOpType, moduloOpType, trimOpType, toStringOpType,
		keysOpType, lengthOpType, notOpType, changeCaseOpType, toNumberOpType, isKeyOpType, envOpType, envsubstOpType,
		getPathOpType, getKindOpType, getTagOpType, getStyleOpType,
		getCommentOpType, getAnchorOpType, getAliasOpType, getDocumentIndexOpType, getFileIndexOpType,
		getFilenameOpType, lineOpType, columnOpType:
		return predicate && selectsExistingMaps(expr.LHS, true) && selectsExistingMaps(expr.RHS, true)
	case stringInterpolationOpType:
		return predicate && !strings.Contains(expr.Operation.StringValue, `\(`)
	}
	return false
}

// A subtree moves as one unit. For each name only aliases before its first
// declaration and the last declaration visible outside it can affect a move.
type anchorUse struct {
	reads bool
	last  *CandidateNode
	from  *CandidateNode
}

type anchorUses map[string]anchorUse

func (before anchorUse) then(after anchorUse) anchorUse {
	if before.last == nil {
		before.reads = before.reads || after.reads
	}
	if after.last != nil {
		before.last = after.last
	}
	return before
}

// Fold the smaller set into the larger one to avoid copying all descendant
// names at each level of a recursive sort.
func combineAnchorUses(before, after anchorUses) anchorUses {
	if len(before) < len(after) {
		after.prepend(before)
		return after
	}
	for name, use := range after {
		before[name] = before[name].then(use)
	}
	return before
}

func (uses anchorUses) prepend(earlier anchorUses) {
	for name, use := range earlier {
		uses[name] = use.then(uses[name])
	}
}

// The first selected ancestor indexes its descendants. When a child is
// selected first, its subtree summary is saved for the parent instead.
type mapAnchors struct {
	pairs    []anchorUses
	subtree  anchorUses
	selected bool
}

type anchorSorter struct {
	index     map[*CandidateNode]*mapAnchors
	lookAhead bool
}

func (s anchorSorter) state(node *CandidateNode) *mapAnchors {
	if s.index[node] == nil {
		s.index[node] = &mapAnchors{}
	}
	return s.index[node]
}

// Walk the physical YAML stream. Following an alias would visit the same
// declaration twice and could loop on a self-reference.
func (s anchorSorter) scan(uses anchorUses, node *CandidateNode) anchorUses {
	if node.Kind == AliasNode || node.Anchor != "" {
		if uses == nil {
			uses = make(anchorUses)
		}
		if node.Kind == AliasNode {
			uses[node.Value] = uses[node.Value].then(anchorUse{reads: true})
			return uses
		}
		uses[node.Anchor] = uses[node.Anchor].then(anchorUse{last: node})
	}
	if node.Kind == MappingNode && len(node.Content) >= 4 && (s.lookAhead || s.index[node] != nil) {
		if state := s.index[node]; state != nil && state.subtree != nil {
			child := state.subtree
			state.subtree = nil
			return combineAnchorUses(uses, child)
		}
		if outOfOrder, needsIndex := sortableKeys(node.Content); outOfOrder && needsIndex {
			return combineAnchorUses(uses, s.scanMap(node))
		}
	}
	// Sequences and maps that need no pair index contribute only their
	// events, in the order in which they will be written.
	for _, child := range node.Content {
		uses = s.scan(uses, child)
	}
	return uses
}

func (s anchorSorter) scanMap(node *CandidateNode) anchorUses {
	pairs := make([]anchorUses, len(node.Content)/2)
	largest := 0
	for i := range pairs {
		keyUses := s.scan(nil, node.Content[2*i])
		pairs[i] = s.scan(keyUses, node.Content[2*i+1])
		if len(pairs[i]) > len(pairs[largest]) {
			largest = i
		}
	}
	// Reuse the largest pair as the parent summary. Keep only names
	// shared with siblings for that pair's own ordering constraints. The
	// other summaries stay intact for sorting this map later.
	uses := pairs[largest]
	pairs[largest] = nil
	for _, pair := range pairs {
		for name := range pair {
			if use, shared := uses[name]; shared {
				if pairs[largest] == nil {
					pairs[largest] = make(anchorUses)
				}
				pairs[largest][name] = use
			}
		}
	}
	for i := largest - 1; i >= 0; i-- {
		uses.prepend(pairs[i])
	}
	for _, pair := range pairs[largest+1:] {
		uses = combineAnchorUses(uses, pair)
	}
	s.state(node).pairs = pairs
	return uses
}

type anchoredPair struct {
	key, value *CandidateNode
	uses       anchorUses
	next       []*anchoredPair
	blocked    int
}

func (p *anchoredPair) after(previous *anchoredPair) {
	if previous != nil {
		previous.next = append(previous.next, p)
		p.blocked++
	}
}

// Sorting cannot change bindings inside a single pair. Avoid scanning a
// potentially large subtree when no other pair can contain an anchor or alias.
func mayContainAnchors(node *CandidateNode) bool {
	return node.Anchor != "" || node.Kind == AliasNode || len(node.Content) > 0
}

// Legacy merges can depend on key order. Check the live source here and
// also check the declaration a reader will see before moving a named alias.
func sortableKeys(content []*CandidateNode) (outOfOrder, needsIndex bool) {
	if len(content)%2 != 0 {
		return false, false
	}
	possible := 0
	for i := 0; i < len(content); i += 2 {
		key := content[i]
		if key.Kind == AliasNode || (hasMergeTag(key) && key.Value != "<<") {
			return false, false
		}
		if mayContainAnchors(key) || mayContainAnchors(content[i+1]) {
			possible++
		}
		if i > 0 && content[i-2].Value > key.Value {
			outOfOrder = true
		}
		source := legacyMergeSource(key, content[i+1])
		if source != nil && source.Kind == AliasNode {
			source = source.Alias
		}
		if source != nil && len(source.Content) > 0 {
			return false, false
		}
	}
	return outOfOrder, possible > 1
}

func hasMergeTag(key *CandidateNode) bool {
	return key.Tag == "!!merge" || key.Tag == "tag:yaml.org,2002:merge"
}

func legacyMergeSource(key, node *CandidateNode) *CandidateNode {
	if key.Value != "<<" || ConfiguredYamlPreferences.FixMergeAnchorToSpec {
		return nil
	}
	// Legacy explode also applies aliases under a quoted "<<". A literal
	// object or list without direct aliases supplies no merged keys.
	if !hasMergeTag(key) && node.Kind != AliasNode {
		if node.Kind != SequenceNode || !slices.ContainsFunc(node.Content, func(n *CandidateNode) bool { return n.Kind == AliasNode }) {
			return nil
		}
	}
	if node.Kind == SequenceNode && len(node.Content) == 1 {
		return node.Content[0]
	}
	return node
}

// Check for an ancestor that has already been scanned. Assume overlap if
// the walk would cost more than checking the keys. This keeps bottom-up
// selections from repeatedly walking the entire parent chain.
func (s anchorSorter) mayOverlap(node *CandidateNode) bool {
	budget := len(node.Content)
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if state := s.index[parent]; budget == 0 || (state != nil && state.subtree != nil) {
			return true
		}
		budget--
	}
	return false
}

func (s anchorSorter) sort(node *CandidateNode) {
	content := node.Content
	state := s.index[node]
	outOfOrder, needsIndex := sortableKeys(content)
	if !outOfOrder {
		return
	}
	if needsIndex && state.pairs == nil {
		s.lookAhead = s.lookAhead && s.mayOverlap(node)
		state.subtree = s.scanMap(node)
		if state.subtree == nil {
			// A parent can reuse an empty summary too.
			state.subtree = make(anchorUses)
		}
	}
	pairs := state.pairs
	state.pairs = nil
	entries := make([]anchoredPair, len(content)/2)
	order := make(readyPairs, len(entries))
	declared := make(map[string]*CandidateNode)
	for i := range entries {
		pair := &entries[i]
		pair.key, pair.value = content[2*i], content[2*i+1]
		if pairs != nil {
			pair.uses = pairs[i]
		}
		if source := legacyMergeSource(pair.key, pair.value); source != nil && source.Kind == AliasNode {
			writer := declared[source.Value]
			if writer == nil || len(writer.Content) > 0 {
				return
			}
		}
		for name, use := range pair.uses {
			if use.reads {
				use.from = declared[name]
				pair.uses[name] = use
			}
			if use.last != nil {
				declared[name] = use.last
			}
		}
		order[i] = pair
	}
	sort.Stable(order)
	if !order.preservesBindings(declared) {
		order.constrain(entries)
	}

	node.Content = make([]*CandidateNode, 0, len(content))
	for _, pair := range order {
		node.Content = append(node.Content, pair.key, pair.value)
	}
}

// Compare the preceding declaration for each incoming alias and the final
// declaration a later alias would see. Repeated names can have equal values.
func (order readyPairs) preservesBindings(last map[string]*CandidateNode) bool {
	active := make(map[string]*CandidateNode)
	for _, pair := range order {
		for name, use := range pair.uses {
			if use.reads && active[name] != use.from {
				return false
			}
			if use.last != nil {
				active[name] = use.last
			}
		}
	}
	return maps.Equal(active, last)
}

type readyPairs []*anchoredPair

func (order readyPairs) Len() int           { return len(order) }
func (order readyPairs) Less(i, j int) bool { return order[i].key.Value < order[j].key.Value }
func (order readyPairs) Swap(i, j int)      { order[i], order[j] = order[j], order[i] }
func (order *readyPairs) Push(x any)        { *order = append(*order, x.(*anchoredPair)) }
func (order *readyPairs) Pop() any {
	last := len(*order) - 1
	p := (*order)[last]
	*order = (*order)[:last]
	return p
}

// All edges point forward in input order. Emit the alphabetically first
// available pair while keeping each alias between its writer and the next.
func (order readyPairs) constrain(entries []anchoredPair) {
	writers := make(map[string]*anchoredPair)
	readers := make(map[string][]*anchoredPair)
	for i := range entries {
		pair := &entries[i]
		for name, use := range pair.uses {
			pair.after(writers[name])
			if use.last != nil {
				for _, reader := range readers[name] {
					pair.after(reader)
				}
				readers[name] = nil
				writers[name] = pair
			} else if use.reads {
				readers[name] = append(readers[name], pair)
			}
		}
	}
	// A sorted subset is already a valid min-heap.
	var ready readyPairs
	for i, pair := range order {
		if i > 0 && pair.key.Value == order[i-1].key.Value {
			pair.after(order[i-1])
		}
		if pair.blocked == 0 {
			ready = append(ready, pair)
		}
	}
	for i := range order {
		p := heap.Pop(&ready).(*anchoredPair)
		order[i] = p
		for _, next := range p.next {
			next.blocked--
			if next.blocked == 0 {
				heap.Push(&ready, next)
			}
		}
	}
}
