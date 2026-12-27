package yqlib

import (
	"slices"
	"sort"
)

func sortKeysOperator(d *dataTreeNavigator, context Context, expressionNode *ExpressionNode) (Context, error) {
	for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
		candidate := el.Value.(*CandidateNode)
		rhs, err := d.GetMatchingNodes(context.SingleReadonlyChildContext(candidate), expressionNode.RHS)
		if err != nil {
			return Context{}, err
		}
		targets := make(map[*CandidateNode]bool)
		var presence map[*CandidateNode]bool
		if rhs.MatchingNodes.Len() > 1 {
			presence = make(map[*CandidateNode]bool)
		}
		var ordered []*CandidateNode
		plan := make(sortKeyPlan)
		for child := rhs.MatchingNodes.Front(); child != nil; child = child.Next() {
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
		ancestors := make(map[*CandidateNode]*CandidateNode)
		var highest func(*CandidateNode) *CandidateNode
		highest = func(n *CandidateNode) *CandidateNode {
			if n == nil {
				return nil
			}
			if top, ok := ancestors[n]; ok {
				return top
			}
			top := highest(n.Parent)
			if top == nil && targets[n] {
				top = n
			}
			ancestors[n] = top
			return top
		}
		if len(ordered) > 1 {
			for _, node := range ordered {
				highest(node)
			}
		}
		for _, node := range ordered {
			if !targets[node] {
				continue
			}
			if root := ancestors[node]; root != nil && targets[root] {
				sortAnchoredKeys(root, targets, plan, &documents)
			}
			// A detached copy can retain a parent that no longer contains it.
			if targets[node] {
				sortAnchoredKeys(node, targets, plan, &documents)
			}
		}
		for node, content := range plan {
			node.Content = content
		}
	}
	return context, nil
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
