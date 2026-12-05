package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type emptySpinLoopRule struct{}

// NewEmptySpinLoopRule constructs the rule for empty for loops that spin.
func NewEmptySpinLoopRule() Rule {
	return emptySpinLoopRule{}
}

func (emptySpinLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "empty-spin-loop",
		Summary: "detects empty for loops that spin, using a whole CPU core",
		Documentation: "An empty for {} loop spins as fast as it can and keeps a CPU core busy. To wait forever, use select {}; to wait for an event, block on a channel or a sync primitive. An empty loop whose condition only reads variables or fields is no better: nothing in the loop changes the condition, so it either never ends or depends on a data race with another goroutine. Staticcheck reports the same mistake as SA5002.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt},
		Categories: []Category{CategoryCorrectness, CategoryPerformance},
		KnownLimitations: []string{
			"Only loops with an empty body and no init or post statement are reported, as in Staticcheck.",
			"A condition that calls anything, including a conversion, receives from a channel, or takes an address may change between iterations, so it is not reported. A false constant condition, for false {}, is a debugging aid and is not reported either.",
			"Staticcheck reports a loop with a condition twice, once for the condition and once for the spinning; this rule reports it once with both reasons.",
		},
		Examples: []Example{
			{
				Title: "Block instead of spinning",
				Incorrect: "go serve()\nfor {\n}",
				Correct: "go serve()\nselect {}",
			},
		},
	}
}

func (emptySpinLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	loop, ok := node.(*ast.ForStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"empty-spin-loop requires a for statement and type information",
		)
	}
	if len(loop.Body.List) != 0 || loop.Init != nil || loop.Post != nil {
		return nil, nil
	}
	message := "this loop will spin, using 100% CPU"
	end := loop.For + token.Pos(len(token.FOR.String()))
	if loop.Cond != nil {
		end = loop.Cond.End()
		if spinConditionMayChange(loop.Cond) || falseConstantCondition(ctx, loop.Cond) {
			return nil, nil
		}
		message = "loop condition never changes or has a race condition, and this loop will spin, using 100% CPU"
	}
	range_, err := ctx.PositionRange(loop.For, end)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "empty-spin-loop",
			Message: message,
			Range: range_,
			Help: "block on a channel, a sync primitive, or select {} instead of spinning",
		},
	}, nil
}

// spinConditionMayChange reports whether a loop condition calls anything,
// receives from a channel, or takes an address, any of which may change its
// value between iterations.
func spinConditionMayChange(condition ast.Expr) bool {
	changes := false
	ast.Inspect(
		condition,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.CallExpr, *ast.BadExpr:
				changes = true
			case *ast.UnaryExpr:
				changes = changes || node.Op == token.ARROW || node.Op == token.AND
			case *ast.FuncLit:
				return false
			}
			return !changes
		},
	)
	return changes
}

// falseConstantCondition reports whether a loop condition is an identifier
// naming a false constant.
func falseConstantCondition(ctx *TypesContext, condition ast.Expr) bool {
	identifier, ok := condition.(*ast.Ident)
	if !ok {
		return false
	}
	value, ok := ctx.Info().ObjectOf(identifier).(*types.Const)
	return ok && value.Val().Kind() == constant.Bool && !constant.BoolVal(value.Val())
}
