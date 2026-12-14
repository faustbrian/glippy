package rules

import (
	"go/ast"
	"go/types"
	"slices"
)

// ReceiverCopyUses gives ReceiverCopyTaken what it needs to know about the
// code around a receiver-copy call: the parent of a node, the copy result
// of a call, or -1 when it returns no copy, and the summaries of a call's
// argument and receiver.
type ReceiverCopyUses struct {
	Parent func(ast.Node) ast.Node
	CopyResult func(*ast.CallExpr) int
	ParameterEffect func(*ast.CallExpr, int) ParameterEffectSummary
	ReceiverEffect func(*ast.CallExpr) ParameterEffectSummary
}

// ReceiverCopyTaken reports whether something takes over the copy a
// receiver-copy call returns: a binding other than the blank identifier, a
// Close call on it, a callee parameter or method receiver that closes or
// keeps it, or any use this does not recognize. A copy used as a
// statement, discarded, lent for formatting, or lent to a callee or method
// that only borrows it is not taken over, and neither is a copy of such a
// copy.
func ReceiverCopyTaken(info *types.Info, call *ast.CallExpr, uses ReceiverCopyUses) bool {
	var node ast.Node = call
	parent := uses.Parent(node)
	for _, nested := parent.(*ast.ParenExpr); nested; _, nested = parent.(*ast.ParenExpr) {
		node, parent = parent, uses.Parent(parent)
	}
	switch parent := parent.(type) {
	case *ast.ExprStmt:
		return false
	case *ast.AssignStmt:
		return !blankCopyTarget(parent.Lhs, parent.Rhs, node, uses.CopyResult(call))
	case *ast.ValueSpec:
		return !blankCopyTarget(
			identifierExpressions(parent.Names),
			parent.Values,
			node,
			uses.CopyResult(call),
		)
	case *ast.CallExpr:
		for index, argument := range parent.Args {
			if argument == node {
				summary := uses.ParameterEffect(parent, index)
				return !FormattingBorrow(info, parent, index) &&
					(!summary.Known ||
						summary.GuaranteesAny(
							ParameterEffectClose |
								ParameterEffectTransfer,
						))
			}
		}
	case *ast.SelectorExpr:
		outer, _ := uses.Parent(parent).(*ast.CallExpr)
		if outer == nil || outer.Fun != parent {
			return true
		}
		if uses.CopyResult(outer) >= 0 {
			return ReceiverCopyTaken(info, outer, uses)
		}
		summary := uses.ReceiverEffect(outer)
		return parent.Sel.Name == "Close" ||
			!summary.Known ||
			summary.GuaranteesAny(ParameterEffectClose | ParameterEffectTransfer)
	}
	return true
}

// blankCopyTarget reports whether an assignment binds the copy that value
// produces at result copyResult to the blank identifier.
func blankCopyTarget(targets, values []ast.Expr, value ast.Node, copyResult int) bool {
	target := copyResult
	if len(values) != 1 {
		target = slices.Index(values, value.(ast.Expr))
	}
	identifier, _ := targets[target].(*ast.Ident)
	return identifier != nil && identifier.Name == "_"
}

func identifierExpressions(identifiers []*ast.Ident) []ast.Expr {
	expressions := make([]ast.Expr, len(identifiers))
	for index, identifier := range identifiers {
		expressions[index] = identifier
	}
	return expressions
}
