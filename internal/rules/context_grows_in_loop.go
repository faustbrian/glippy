package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type contextGrowsInLoopRule struct{}

// NewContextGrowsInLoopRule constructs the rule for contexts derived from
// themselves on every loop iteration.
func NewContextGrowsInLoopRule() Rule {
	return contextGrowsInLoopRule{}
}

func (contextGrowsInLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "context-grows-in-loop",
		Summary: "detects a context reassigned from itself inside a loop",
		Documentation: "ctx = context.WithValue(ctx, key, value) inside a loop wraps the context once more on every iteration. Each layer keeps the previous one alive, so memory grows with the iteration count, and every ctx.Value lookup walks the whole chain, so lookups slow down too. With WithCancel or WithTimeout, every iteration also adds a child that its parent tracks until it is canceled. Derive the context into a variable declared inside the loop, or derive it once before the loop. The rule reports an assignment, inside a for or range loop, of the result of a call that returns a context.Context to a variable declared outside the loop, when the call is passed that same variable. This is golangci-lint's fatcontext.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Only local variables are tracked; a context stored in a struct field and rederived from it in a loop is not reported.",
			"A loop that resets the variable before deriving it, or always leaves after deriving it, does not grow the chain but is still reported.",
		},
		Examples: []Example{
			{
				Title: "Derive the context inside the loop",
				Incorrect: "for _, item := range items {\n\tctx = context.WithValue(ctx, itemKey, item)\n\tprocess(ctx)\n}",
				Correct: "for _, item := range items {\n\titemCtx := context.WithValue(ctx, itemKey, item)\n\tprocess(itemCtx)\n}",
			},
		},
	}
}

func (contextGrowsInLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("context-grows-in-loop requires type information")
	}
	var body *ast.BlockStmt
	switch loop := node.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		body = loop.Body
	default:
		return nil, fmt.Errorf("context-grows-in-loop requires a loop")
	}
	var findings []Finding
	var runErr error
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			switch child := child.(type) {
			case *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
				// Nested loops report their own assignments, and a function
				// literal runs on its own schedule.
				return false
			case *ast.AssignStmt:
				if runErr == nil {
					runErr = appendContextGrowth(ctx, node, child, &findings)
				}
			}
			return runErr == nil
		},
	)
	if runErr != nil {
		return nil, runErr
	}
	return findings, nil
}

// appendContextGrowth reports an assignment that derives a context from a
// variable declared outside loop and stores it back into that variable.
func appendContextGrowth(
	ctx *TypesContext,
	loop ast.Node,
	assignment *ast.AssignStmt,
	findings *[]Finding,
) error {
	if assignment.Tok != token.ASSIGN || len(assignment.Rhs) != 1 {
		return nil
	}
	call, ok := ast.Unparen(assignment.Rhs[0]).(*ast.CallExpr)
	if !ok || len(assignment.Lhs) == 0 {
		return nil
	}
	target, ok := ast.Unparen(assignment.Lhs[0]).(*ast.Ident)
	if !ok {
		return nil
	}
	variable, ok := ctx.Info().Uses[target].(*types.Var)
	if !ok ||
		!isContextType(variable.Type()) ||
		(variable.Pos() >= loop.Pos() && variable.Pos() < loop.End()) {
		return nil
	}
	result := ctx.Info().TypeOf(call)
	if tuple, isTuple := result.(*types.Tuple); isTuple {
		result = tuple.At(0).Type()
	}
	if !isContextType(result) {
		return nil
	}
	passed := false
	for _, argument := range call.Args {
		identifier, isIdent := ast.Unparen(argument).(*ast.Ident)
		passed = passed || (isIdent && ctx.Info().Uses[identifier] == variable)
	}
	if !passed {
		return nil
	}
	range_, err := ctx.Range(assignment)
	if err != nil {
		return err
	}
	*findings = append(
		*findings,
		Finding{
			MessageKey: "context-grows-in-loop",
			Message: variable.Name() +
				" is derived from itself on every iteration, so its chain grows with the loop",
			Range: range_,
			Help: "derive the context into a variable declared inside the loop",
		},
	)
	return nil
}
