package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type swallowedErrorRule struct{}

// NewSwallowedErrorRule constructs the rule for error branches that return a
// nil error.
func NewSwallowedErrorRule() Rule {
	return swallowedErrorRule{}
}

func (swallowedErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "swallowed-error",
		Summary: "detects returns of a nil error from the branch that found an error",
		Documentation: "if err != nil { return nil } checks for a failure and then reports success: the caller never learns that the operation failed, and the error is gone; when that is a mistake, the branch meant to return err. The rule also reports the mirror image, return err in a branch where err == nil holds, which returns success while reading as if it returned the error. A branch that uses the checked error in any way, such as logging it, comparing it or wrapping it, is taken to have handled it and is not reported. Most branches that return nil do so on purpose: a parse failure that becomes a false result, a denied outcome or a context that ended. The rule is therefore opt-in, for code bases that want every such branch to say why with a suppression. This is golangci-lint's nilerr.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only a comparison of a variable of type error with nil, alone in the if condition, is recognized; err != nil && retry and errors.Is checks are not.",
			"Only returns whose error result is written out are checked; a bare return of named results is not.",
			"The branch counts as handling the error when it mentions the variable anywhere, even in a call that ignores it.",
		},
		Examples: []Example{
			{
				Title: "Return the error the branch found",
				Incorrect: "if err != nil {\n\treturn nil\n}",
				Correct: "if err != nil {\n\treturn err\n}",
			},
		},
	}
}

func (swallowedErrorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("swallowed-error requires type information")
	}
	var body *ast.BlockStmt
	var signature *types.Signature
	switch function := node.(type) {
	case *ast.FuncDecl:
		body = function.Body
		if object := ctx.Info().Defs[function.Name]; object != nil {
			signature, _ = object.Type().(*types.Signature)
		}
	case *ast.FuncLit:
		body = function.Body
		signature, _ = ctx.Info().TypeOf(function).(*types.Signature)
	default:
		return nil, fmt.Errorf("swallowed-error requires a function")
	}
	if body == nil ||
		signature == nil ||
		signature.Results().Len() == 0 ||
		!isBuiltinErrorType(signature.Results().At(signature.Results().Len() - 1).Type()) {
		return nil, nil
	}
	results := signature.Results().Len()
	var findings []Finding
	reported := make(map[*ast.ReturnStmt]bool)
	var runErr error
	walkOwnedBody(
		body,
		func(node ast.Node) {
			statement, ok := node.(*ast.IfStmt)
			if !ok || runErr != nil {
				return
			}
			checked, nonNil, nilBranch := swallowedErrorBranches(ctx.Info(), statement)
			if checked == nil {
				return
			}
			if nonNil != nil && !mentionsObject(ctx.Info(), nonNil, checked) {
				for _, returned := range ownedReturns(nonNil) {
					if reported[returned] ||
						len(returned.Results) != results ||
						!isNilLiteral(
							ctx.Info(),
							returned.Results[results - 1],
						) {
						continue
					}
					reported[returned] = true
					runErr = appendSwallowedErrorFinding(
						ctx,
						&findings,
						returned,
						"returns a nil error from the branch where " +
							checked.Name() +
							" != nil",
						"return " +
							checked.Name() +
							", or handle it and say why it is dropped",
					)
				}
			}
			if nilBranch != nil && !assignsObject(ctx.Info(), nilBranch, checked) {
				for _, returned := range ownedReturns(nilBranch) {
					if len(returned.Results) != results {
						continue
					}
					last, isIdent := ast.Unparen(
						returned.Results[results - 1],
					).(*ast.Ident)
					if !isIdent ||
						ctx.Info().Uses[last] != checked ||
						reported[returned] {
						continue
					}
					reported[returned] = true
					runErr = appendSwallowedErrorFinding(
						ctx,
						&findings,
						returned,
						"returns " +
							checked.Name() +
							" from the branch where it is nil",
						"return nil, or return the error this branch meant to report",
					)
				}
			}
		},
	)
	if runErr != nil {
		return nil, runErr
	}
	return findings, nil
}

func appendSwallowedErrorFinding(
	ctx *TypesContext,
	findings *[]Finding,
	returned *ast.ReturnStmt,
	message, help string,
) error {
	range_, err := ctx.Range(returned)
	if err != nil {
		return err
	}
	*findings = append(
		*findings,
		Finding{MessageKey: "swallowed-error", Message: message, Range: range_, Help: help},
	)
	return nil
}

// swallowedErrorBranches returns the error variable an if statement compares
// with nil, the block where it is not nil and the block where it is nil. A
// block is nil when the statement has no such branch.
func swallowedErrorBranches(
	info *types.Info,
	statement *ast.IfStmt,
) (*types.Var, *ast.BlockStmt, *ast.BlockStmt) {
	comparison, ok := ast.Unparen(statement.Cond).(*ast.BinaryExpr)
	if !ok || (comparison.Op != token.NEQ && comparison.Op != token.EQL) {
		return nil, nil, nil
	}
	operand := comparison.X
	if isNilLiteral(info, operand) {
		operand = comparison.Y
	} else if !isNilLiteral(info, comparison.Y) {
		return nil, nil, nil
	}
	identifier, ok := ast.Unparen(operand).(*ast.Ident)
	if !ok {
		return nil, nil, nil
	}
	checked, ok := info.Uses[identifier].(*types.Var)
	if !ok || !isBuiltinErrorType(checked.Type()) {
		return nil, nil, nil
	}
	otherwise, _ := statement.Else.(*ast.BlockStmt)
	if comparison.Op == token.NEQ {
		return checked, statement.Body, otherwise
	}
	return checked, otherwise, statement.Body
}

func isNilLiteral(info *types.Info, expression ast.Expr) bool {
	return info.Types[ast.Unparen(expression)].IsNil()
}

// ownedReturns lists the return statements of a block that return from the
// enclosing function, leaving out those of nested function literals.
func ownedReturns(block *ast.BlockStmt) []*ast.ReturnStmt {
	var returns []*ast.ReturnStmt
	walkOwnedBody(
		block,
		func(node ast.Node) {
			if returned, ok := node.(*ast.ReturnStmt); ok {
				returns = append(returns, returned)
			}
		},
	)
	return returns
}

// mentionsObject reports whether any identifier in root refers to object.
func mentionsObject(info *types.Info, root ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == object {
				found = true
			}
			return !found
		},
	)
	return found
}

// assignsObject reports whether root assigns object or takes its address, so
// that it may no longer hold the value the branch condition tested.
func assignsObject(info *types.Info, root ast.Node, object types.Object) bool {
	refers := func(expression ast.Expr) bool {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		return ok && info.Uses[identifier] == object
	}
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					found = found || refers(target)
				}
			case *ast.RangeStmt:
				found = found ||
					(node.Key != nil && refers(node.Key)) ||
					(node.Value != nil && refers(node.Value))
			case *ast.UnaryExpr:
				found = found || (node.Op == token.AND && refers(node.X))
			}
			return !found
		},
	)
	return found
}

// walkOwnedBody visits every node under root except those of nested function
// literals, which return from themselves.
func walkOwnedBody(root ast.Node, visit func(ast.Node)) {
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if _, nested := node.(*ast.FuncLit); nested {
				return false
			}
			if node != nil {
				visit(node)
			}
			return node != nil
		},
	)
}
