package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type singleIterationLoopRule struct{}

// NewSingleIterationLoopRule constructs the rule for loops whose body
// always leaves the loop at the end of the first iteration.
func NewSingleIterationLoopRule() Rule {
	return singleIterationLoopRule{}
}

func (singleIterationLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "single-iteration-loop",
		Summary: "detects loops that exit unconditionally after one iteration",
		Documentation: "A loop whose body ends in an unconditional break or return runs at most once. When the body also branches, the exit was usually meant to sit inside one of the branches, or the loop was meant to be an if. Ranging over a map or a function iterator to take one element is a common idiom and is not reported. Staticcheck reports the same mistake as SA4004.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt, NodeRangeStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a break or return directly in the loop body is an unconditional exit, and only when the body has at least two statements and one of them is an if, for, range, switch, or select statement, as in Staticcheck.",
			"A goto anywhere in the loop, an unlabeled continue anywhere in it, even in a nested loop or function literal, or a continue labeled for this loop prevents a report.",
			"Range loops are reported only over slices, arrays, pointers to arrays, strings, integers, and channels, including type parameters whose every type is one of those. Ranging over a map or a function iterator to take one element is an idiom.",
			"Staticcheck does not look at loops nested in a loop it skips; this rule judges every loop on its own.",
			"For a type parameter, every type named in its constraint's unions counts, even one the constraint's other terms exclude, so a constraint such as interface{ ~[]int | ~map[int]int; ~[]int } is treated as allowing a map and is not reported, while Staticcheck computes the exact type set.",
		},
		Examples: []Example{
			{
				Title: "Move the exit into the branch",
				Incorrect: "for _, item := range items {\n\tif item.ready {\n\t\tuse(item)\n\t}\n\tbreak\n}",
				Correct: "for _, item := range items {\n\tif item.ready {\n\t\tuse(item)\n\t\tbreak\n\t}\n}",
			},
		},
	}
}

func (singleIterationLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("single-iteration-loop requires type information")
	}
	var body *ast.BlockStmt
	switch loop := node.(type) {
	case *ast.ForStmt:
		body = loop.Body
	case *ast.RangeStmt:
		if !rangeOnceIsSuspicious(ctx.Info().TypeOf(loop.X)) {
			return nil, nil
		}
		body = loop.Body
	default:
		return nil, fmt.Errorf("single-iteration-loop requires a for or range statement")
	}
	if len(body.List) < 2 {
		return nil, nil
	}
	labels := loopLabels(ctx)
	targetsLoop := func(label *ast.Ident) bool {
		return label == nil || labels[ctx.Info().ObjectOf(label)] == node
	}
	var exit ast.Stmt
	branching := false
	for _, statement := range body.List {
		switch statement := statement.(type) {
		case *ast.BranchStmt:
			if statement.Tok == token.BREAK && targetsLoop(statement.Label) {
				exit = statement
			}
			if statement.Tok == token.CONTINUE && targetsLoop(statement.Label) {
				return nil, nil
			}
		case *ast.ReturnStmt:
			exit = statement
		case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.SelectStmt:
			branching = true
		}
	}
	if exit == nil || !branching {
		return nil, nil
	}
	repeats := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if branch, ok := node.(*ast.BranchStmt); ok {
				repeats = repeats ||
					branch.Tok == token.GOTO ||
					branch.Tok == token.CONTINUE && targetsLoop(branch.Label)
			}
			return !repeats
		},
	)
	if repeats {
		return nil, nil
	}
	range_, err := ctx.Range(exit)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "single-iteration-loop",
			Message: "the surrounding loop is unconditionally terminated",
			Range: range_,
			Help: "move the exit into the branch that should end the loop, or replace the loop with an if",
		},
	}, nil
}

// loopLabels maps each label object in the file to the statement it labels.
func loopLabels(ctx *TypesContext) map[types.Object]ast.Stmt {
	build := func() any {
		labels := make(map[types.Object]ast.Stmt)
		ast.Inspect(
			ctx.Syntax(),
			func(node ast.Node) bool {
				if labeled, ok := node.(*ast.LabeledStmt); ok {
					labels[ctx.Info().ObjectOf(labeled.Label)] = labeled.Stmt
				}
				return true
			},
		)
		return labels
	}
	return ctx.memoized("single-iteration-loop labels", build).(map[types.Object]ast.Stmt)
}

// rangeOnceIsSuspicious reports whether every type a range expression may
// have is one whose single iteration is not an idiom: a slice, array,
// pointer to array, basic type, or channel.
func rangeOnceIsSuspicious(rangeType types.Type) bool {
	// Ranging over a type parameter needs a core type, so a type-checked
	// range always has at least one term.
	for _, term := range rangeTypeTerms(rangeType) {
		switch term.Underlying().(type) {
		case *types.Slice, *types.Array, *types.Pointer, *types.Basic, *types.Chan:
		default:
			return false
		}
	}
	return true
}

// rangeTypeTerms returns the types a range expression may have: the type
// itself, or each type in a type parameter's type set.
func rangeTypeTerms(rangeType types.Type) []types.Type {
	parameter, ok := types.Unalias(rangeType).(*types.TypeParam)
	if !ok {
		return []types.Type{rangeType}
	}
	return constraintTerms(parameter.Constraint().Underlying().(*types.Interface))
}
