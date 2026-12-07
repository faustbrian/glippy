package rules_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestInfiniteRecursionRequiresControlFlowContext(t *testing.T) {
	t.Parallel()

	rule := rules.NewInfiniteRecursionRule().(rules.ControlFlowRule)
	if findings, err := rule.RunControlFlow(nil); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(nil) = %#v, %v", findings, err)
	}
}

func TestInfiniteRecursionSkipsFunctionLiteralsAndReportsRangeErrors(t *testing.T) {
	t.Parallel()

	typesContext, syntax := mismatchedTypesContext(
		t,
		"package sample\n\nfunc recurse() {\n\trecurse()\n\t_ = func() {}\n}\n",
	)
	function := syntax.Decls[0].(*ast.FuncDecl)
	rule := rules.NewInfiniteRecursionRule().(rules.ControlFlowRule)
	literal := function.Body.List[1].(*ast.AssignStmt).Rhs[0].(*ast.FuncLit)
	literalContext := rules.NewControlFlowContext(
		typesContext,
		literal,
		literal.Body,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	if findings, err := rule.RunControlFlow(literalContext); err != nil || findings != nil {
		t.Fatalf("RunControlFlow(function literal) = %#v, %v", findings, err)
	}
	declarationContext := rules.NewControlFlowContext(
		typesContext,
		function,
		function.Body,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	if findings, err := rule.RunControlFlow(declarationContext); err == nil || findings != nil {
		t.Fatalf("RunControlFlow(mismatched source) = %#v, %v", findings, err)
	}
}

func TestInfiniteRecursionNeedsGraphForDeferredSelfCall(t *testing.T) {
	t.Parallel()

	typesContext, syntax := mismatchedTypesContext(
		t,
		"package sample\n\nfunc recurse() {\n\tdefer recurse()\n}\n",
	)
	function := syntax.Decls[0].(*ast.FuncDecl)
	rule := rules.NewInfiniteRecursionRule().(rules.ControlFlowRule)
	ctx := rules.NewControlFlowContext(
		typesContext,
		function,
		function.Body,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)
	if findings, err := rule.RunControlFlow(ctx); err != nil || findings != nil {
		t.Fatalf("RunControlFlow(no graph) = %#v, %v", findings, err)
	}
}
