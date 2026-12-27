package yqlib

import (
	"container/list"
	"slices"
	"sort"
	"strings"
)

func sortKeysOperator(d *dataTreeNavigator, context Context, expressionNode *ExpressionNode) (Context, error) {
	if expressionNode.RHS == nil || expressionNode.RHS.Operation.OperationType == selfReferenceOpType {
		sortSelectedKeyMaps(context.MatchingNodes)
		return context, nil
	}
	var selected *list.List
	if context.MatchingNodes.Len() > 1 && localSortKeySelector(expressionNode.RHS) {
		selected = list.New()
	}
	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		candidate := el.Value.(*CandidateNode)
		rhs, err := d.GetMatchingNodes(context.SingleReadonlyChildContext(candidate), expressionNode.RHS)
		if err != nil {
			return Context{}, err
		}
		if selected == nil {
			sortSelectedKeyMaps(rhs.MatchingNodes)
		} else {
			selected.PushBackList(rhs.MatchingNodes)
		}
	}
	if selected != nil {
		sortSelectedKeyMaps(selected)
	}
	return context, nil
}

// Paths and local filters can select siblings for a single plan. Other
// expressions may edit a node or inspect the result of an earlier sibling sort.
func localSortKeySelector(n *ExpressionNode) bool {
	if n == nil {
		return true
	}
	switch n.Operation.OperationType {
	case selfReferenceOpType, recursiveDescentOpType, traversePathOpType,
		getTagOpType, getKindOpType, getKeyOpType, valueOpType:
		return true
	case stringInterpolationOpType:
		return !strings.Contains(n.Operation.StringValue, `\(`)
	case pipeOpType, shortPipeOpType, selectOpType, equalsOpType, notEqualsOpType:
		return localSortKeySelector(n.LHS) && localSortKeySelector(n.RHS)
	default:
		return false
	}
}

func sortSelectedKeyMaps(nodes *list.List) {
	targets := make(map[*CandidateNode]bool)
	var presence map[*CandidateNode]bool
	if nodes.Len() > 1 {
		presence = make(map[*CandidateNode]bool)
	}
	var ordered []*CandidateNode
	plan := make(sortKeyPlan)
	for child := nodes.Front(); child != nil; child = child.Next() {
		node := child.Value.(*CandidateNode)
		if node.Kind != MappingNode || len(node.Content) < 4 {
			continue
		}
		if targets[node] {
			continue
		}
		if mayHaveKeyDependencies(node.Content, presence) {
			targets[node] = true
			ordered = append(ordered, node)
		} else {
			plan.sortPlainKeys(node)
		}
	}
	var documents sortKeyDocuments
	for _, root := range sortKeySelectionRoots(ordered, targets) {
		sortAnchoredKeys(root, targets, plan, &documents)
	}
	// A detached copy can point to a parent that no longer contains it.
	for _, node := range ordered {
		if targets[node] {
			sortAnchoredKeys(node, targets, plan, &documents)
		}
	}
	for node, content := range plan {
		node.Content = content
	}
}

// Plan siblings together at their lowest common ancestor: sorting one sibling
// can change which declaration is visible to the next. Walk shared paths once.
func sortKeySelectionRoots(ordered []*CandidateNode, targets map[*CandidateNode]bool) []*CandidateNode {
	if len(ordered) < 2 {
		return ordered
	}
	type path struct {
		child *CandidateNode
		split bool
	}
	paths := make(map[*CandidateNode]path)
	var roots []*CandidateNode
	for _, target := range ordered {
		var child *CandidateNode
		for node := target; node != nil; node = node.Parent {
			entry, seen := paths[node]
			if child != nil {
				if entry.child == nil {
					entry.child = child
				} else if entry.child != child {
					entry.split = true
				}
			}
			paths[node] = entry
			if seen {
				break
			}
			if node.Parent == nil {
				roots = append(roots, node)
			}
			child = node
		}
	}
	for i, root := range roots {
		for !targets[root] && !paths[root].split && paths[root].child != nil {
			root = paths[root].child
		}
		roots[i] = root
	}
	return roots
}

// An entry can move freely when all other entries are anchor-free. Defer the
// largest immediate collection so an unrelated payload often needs no scan.
func mayHaveKeyDependencies(content []*CandidateNode, presence map[*CandidateNode]bool) bool {
	deferred, largest := -1, -1
	for i := 0; i < len(content); i += 2 {
		key, value := content[i], content[i+1]
		size := len(key.Content) + len(value.Content)
		if size > largest && (size > 0 || key.Anchor != "" || value.Anchor != "" || key.Kind == AliasNode || value.Kind == AliasNode) {
			deferred, largest = i, size
		}
	}
	if deferred < 0 {
		return false
	}
	for i := 0; i < len(content); i += 2 {
		if i != deferred && (containsSortAnchor(content[i], presence) || containsSortAnchor(content[i+1], presence)) {
			return true
		}
	}
	return false
}

func containsSortAnchor(node *CandidateNode, presence map[*CandidateNode]bool) bool {
	if node.Kind == AliasNode || node.Anchor != "" {
		return true
	}
	if !node.CanVisitValues() {
		return false
	}
	if known, ok := presence[node]; ok {
		return known
	}
	found := slices.ContainsFunc(node.Content, func(child *CandidateNode) bool { return containsSortAnchor(child, presence) })
	if presence != nil {
		presence[node] = found
	}
	return found
}

type mapKeyPairs []*CandidateNode

func (p mapKeyPairs) Len() int           { return len(p) / 2 }
func (p mapKeyPairs) Less(i, j int) bool { return p[2*i].Value < p[2*j].Value }
func (p mapKeyPairs) Swap(i, j int) {
	i, j = 2*i, 2*j
	p[i], p[j] = p[j], p[i]
	p[i+1], p[j+1] = p[j+1], p[i+1]
}

type sortKeyPlan map[*CandidateNode][]*CandidateNode

func (p sortKeyPlan) sortPlainKeys(node *CandidateNode) {
	if _, planned := p[node]; planned {
		return
	}
	if content, changed := alphabeticalKeyContent(node.Content); changed {
		p[node] = content
	}
}

func alphabeticalKeyContent(content []*CandidateNode) ([]*CandidateNode, bool) {
	if sort.IsSorted(mapKeyPairs(content)) {
		return content, false
	}
	sorted := slices.Clone(content)
	sort.Stable(mapKeyPairs(sorted))
	return sorted, true
}
