package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type nonStrictSortComparatorRule struct{}

// NewNonStrictSortComparatorRule constructs the rule for sort less functions
// that compare with <= or >=.
func NewNonStrictSortComparatorRule() Rule {
	return nonStrictSortComparatorRule{}
}

func (nonStrictSortComparatorRule) Metadata() Metadata {
	return Metadata{
		ID: "non-strict-sort-comparator",
		Summary: "detects sort less functions that compare with <= or >=",
		Documentation: "A less function must be a strict weak ordering: less(a, a) is false. Returning a <= or >= comparison makes equal elements less than each other, so sort.Slice and sort.Sort may order equal elements unpredictably, sort.SliceStable no longer keeps them in their original order, and sort.SliceIsSorted can disagree with the sort. Rust's sort functions panic on such comparators since Rust 1.81. Use < or >, and break ties with a further key if needed.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr, NodeFuncDecl},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only function literals passed directly to sort.Slice, sort.SliceStable, or sort.SliceIsSorted, and Less methods with the sort.Interface signature on types that also have Len and Swap, are checked.",
			"A <= or >= comparison is reported when it is a returned expression or an operand of && and || in one, outside nested calls and function literals; less functions built from helpers or stored in variables are not followed.",
			"No fix is offered because the tie-breaking order is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Use a strict comparison",
				Incorrect: "sort.Slice(items, func(i, j int) bool { return items[i].Rank <= items[j].Rank })",
				Correct: "sort.Slice(items, func(i, j int) bool { return items[i].Rank < items[j].Rank })",
			},
		},
	}
}

func (nonStrictSortComparatorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("non-strict-sort-comparator requires type information")
	}
	var body *ast.BlockStmt
	switch value := node.(type) {
	case *ast.CallExpr:
		function := directStandardFunction(ctx.Info(), value.Fun, "sort")
		if function == nil || len(value.Args) != 2 {
			return nil, nil
		}
		switch function.Name() {
		case "Slice", "SliceStable", "SliceIsSorted":
		default:
			return nil, nil
		}
		literal, _ := ast.Unparen(value.Args[1]).(*ast.FuncLit)
		if literal == nil {
			return nil, nil
		}
		body = literal.Body
	case *ast.FuncDecl:
		if !isSortInterfaceLess(ctx.Info(), value) {
			return nil, nil
		}
		body = value.Body
	default:
		return nil, fmt.Errorf(
			"non-strict-sort-comparator requires a call or function declaration",
		)
	}
	if body == nil {
		return nil, nil
	}
	findings := make([]Finding, 0)
	var walkErr error
	ast.Inspect(
		body,
		func(child ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch value := child.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				if len(value.Results) != 1 {
					return true
				}
				for _, comparison := range nonStrictLeaves(value.Results[0]) {
					range_, err := ctx.Range(comparison)
					if err != nil {
						walkErr = err
						return false
					}
					findings = append(
						findings,
						Finding{
							MessageKey: "non-strict-sort-comparator",
							Message: fmt.Sprintf(
								"less function returns a %s comparison, so equal elements are less than each other",
								comparison.Op,
							),
							Range: range_,
							Help: fmt.Sprintf(
								"use %s and break ties with another key if needed",
								strictOperator(comparison.Op),
							),
						},
					)
				}
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

// nonStrictLeaves returns the <= and >= comparisons that are the expression
// itself or operands of its && and || chains.
func nonStrictLeaves(expression ast.Expr) []*ast.BinaryExpr {
	binary, _ := ast.Unparen(expression).(*ast.BinaryExpr)
	if binary == nil {
		return nil
	}
	switch binary.Op {
	case token.LAND, token.LOR:
		return append(nonStrictLeaves(binary.X), nonStrictLeaves(binary.Y)...)
	case token.LEQ, token.GEQ:
		return []*ast.BinaryExpr{binary}
	default:
		return nil
	}
}

func strictOperator(operator token.Token) string {
	if operator == token.LEQ {
		return "<"
	}
	return ">"
}

// isSortInterfaceLess reports whether the declaration is a Less(int, int)
// bool method of a type that also has Len and Swap methods.
func isSortInterfaceLess(info *types.Info, declaration *ast.FuncDecl) bool {
	if declaration.Recv == nil || declaration.Name.Name != "Less" {
		return false
	}
	function, _ := info.Defs[declaration.Name].(*types.Func)
	if function == nil {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil ||
		signature.Params().Len() != 2 ||
		signature.Results().Len() != 1 ||
		!types.Identical(signature.Params().At(0).Type(), types.Typ[types.Int]) ||
		!types.Identical(signature.Params().At(1).Type(), types.Typ[types.Int]) ||
		!types.Identical(
			signature.Results().At(0).Type().Underlying(),
			types.Typ[types.Bool],
		) {
		return false
	}
	receiver := signature.Recv().Type()
	for _, name := range []string{"Len", "Swap"} {
		object, _, _ := types.LookupFieldOrMethod(receiver, true, function.Pkg(), name)
		if _, method := object.(*types.Func); !method {
			return false
		}
	}
	return true
}
