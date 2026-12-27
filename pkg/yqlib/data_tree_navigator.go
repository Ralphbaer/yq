package yqlib

import (
	"fmt"
	"log/slog"
)

type DataTreeNavigator interface {
	// given the context and an expressionNode,
	// this will process the against the given expressionNode and return
	// a new context of matching candidates
	GetMatchingNodes(context Context, expressionNode *ExpressionNode) (Context, error)

	DeeplyAssign(context Context, path []interface{}, rhsNode *CandidateNode) error
}

// EvaluationPreferences selects the key sorting mode for an evaluator. Its zero value sorts alphabetically.
type EvaluationPreferences struct {
	preserveSortAnchors  bool
	fixMergeAnchorToSpec bool
}

// WithAnchorPreservingKeySort returns evaluation settings using this YAML merge precedence.
func (p YamlPreferences) WithAnchorPreservingKeySort() EvaluationPreferences {
	return EvaluationPreferences{preserveSortAnchors: true, fixMergeAnchorToSpec: p.FixMergeAnchorToSpec}
}

type dataTreeNavigator struct{ prefs EvaluationPreferences }

func NewDataTreeNavigator() DataTreeNavigator {
	return (EvaluationPreferences{}).NewDataTreeNavigator()
}

// NewDataTreeNavigator uses these preferences when evaluating expressions against candidate nodes.
func (p EvaluationPreferences) NewDataTreeNavigator() DataTreeNavigator {
	return &dataTreeNavigator{prefs: p}
}

func (d *dataTreeNavigator) DeeplyAssign(context Context, path []interface{}, rhsCandidateNode *CandidateNode) error {

	assignmentOp := &Operation{OperationType: assignOpType, Preferences: assignPreferences{}}

	if rhsCandidateNode.Kind == MappingNode {
		log.Debug("DeeplyAssign: deeply merging object")
		// if the rhs is a map, we need to deeply merge it in.
		// otherwise we'll clobber any existing fields
		assignmentOp = &Operation{OperationType: multiplyAssignOpType, Preferences: multiplyPreferences{
			AppendArrays:  true,
			TraversePrefs: traversePreferences{DontFollowAlias: true},
			AssignPrefs:   assignPreferences{},
		}}
	}

	rhsOp := &Operation{OperationType: valueOpType, CandidateNode: rhsCandidateNode}

	assignmentOpNode := &ExpressionNode{
		Operation: assignmentOp,
		LHS:       createTraversalTree(path, traversePreferences{}, false),
		RHS:       &ExpressionNode{Operation: rhsOp},
	}

	_, err := d.GetMatchingNodes(context, assignmentOpNode)
	return err
}

func (d *dataTreeNavigator) GetMatchingNodes(context Context, expressionNode *ExpressionNode) (Context, error) {
	if expressionNode == nil {
		log.Debugf("getMatchingNodes - nothing to do")
		return context, nil
	}
	log.Debugf("Processing Op: %v", expressionNode.Operation.toString())
	if log.IsEnabledFor(slog.LevelDebug) {
		for el := context.MatchingNodes.Front(); el != nil; el = el.Next() {
			log.Debug(NodeToString(el.Value.(*CandidateNode)))
		}
	}
	handler := expressionNode.Operation.OperationType.Handler
	if handler != nil {
		return handler(d, context, expressionNode)
	}
	return Context{}, fmt.Errorf("unknown operator %v", expressionNode.Operation.OperationType.Type)

}
