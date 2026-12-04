package rules

import (
	"fmt"
	"go/ast"
	"go/token"

	"golang.org/x/tools/go/ssa"
)

type loopConditionUnchangedRule struct{}

// NewLoopConditionUnchangedRule constructs the rule for for loops whose
// condition variable never changes.
func NewLoopConditionUnchangedRule() Rule {
	return loopConditionUnchangedRule{}
}

func (loopConditionUnchangedRule) Metadata() Metadata {
	return Metadata{
		ID: "loop-condition-unchanged",
		Summary: "detects for loops whose condition variable never changes",
		Documentation: "In for j := 0; j < 10; i++, the post statement changes i while the condition tests j, so the tested variable keeps its initial value for the whole loop. Unless the other side of the condition changes, the loop never runs, never stops, or runs at most once when its body always leaves. This is usually a copied loop header that was not updated. Staticcheck reports the same mistake as SA4008.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a for loop with an init assigning one variable, a binary condition whose left operand is that variable, and an increment or decrement as its post statement is checked, as in Staticcheck.",
			"The variable must keep its initial value everywhere the condition reads it, which SSA proves; a variable whose address is taken or that a closure captures is not reported.",
			"Only the tested variable is proven unchanged; the other side of the condition may change, as in Staticcheck.",
			"Loops in the body of a range-over-func loop are not checked, because the body becomes a synthetic function that SSA rules do not visit; see DEVELOP-6552.",
		},
		Examples: []Example{
			{
				Title: "Advance the variable the condition tests",
				Incorrect: "for j := 0; j < len(row); i++ {",
				Correct: "for j := 0; j < len(row); j++ {",
			},
		},
	}
}

func (loopConditionUnchangedRule) RequiresSSADebug() {}

func (loopConditionUnchangedRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("loop-condition-unchanged requires a complete SSA context")
	}
	findings := make([]Finding, 0)
	var failure error
	inspectOwnedFunction(
		ctx.Syntax(),
		func(node ast.Node) {
			loop, ok := node.(*ast.ForStmt)
			if !ok || failure != nil {
				return
			}
			condition := unchangedLoopCondition(ctx, loop)
			if condition == nil {
				return
			}
			range_, err := ctx.Range(condition)
			if err != nil {
				failure = err
				return
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "loop-condition-unchanged",
					Message: "variable in loop condition never changes",
					Range: range_,
					Help: "advance the variable the condition tests, or test the variable the loop advances; if the body always leaves, write the loop without a post statement",
				},
			)
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// unchangedLoopCondition returns the loop's condition when its left operand
// is the variable the init assigns and SSA proves that variable holds a
// value that is neither a phi nor a load where the condition reads it.
func unchangedLoopCondition(ctx *SSAContext, loop *ast.ForStmt) *ast.BinaryExpr {
	initialization, ok := loop.Init.(*ast.AssignStmt)
	if !ok || len(initialization.Lhs) != 1 || len(initialization.Rhs) != 1 {
		return nil
	}
	condition, ok := loop.Cond.(*ast.BinaryExpr)
	if !ok {
		return nil
	}
	tested, ok := condition.X.(*ast.Ident)
	assigned, assignedOK := initialization.Lhs[0].(*ast.Ident)
	if !ok || !assignedOK || ctx.Info().ObjectOf(tested) != ctx.Info().ObjectOf(assigned) {
		return nil
	}
	if _, ok := loop.Post.(*ast.IncDecStmt); !ok {
		return nil
	}
	value, address := ctx.Function().ValueForExpr(tested)
	if value == nil || address {
		return nil
	}
	switch current := value.(type) {
	case *ssa.Phi:
		return nil
	case *ssa.UnOp:
		if current.Op == token.MUL {
			return nil
		}
	}
	return condition
}
