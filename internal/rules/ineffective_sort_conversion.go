package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type ineffectiveSortConversionRule struct{}

const callSortFunctionFix = "call-sort-function"

// sortSliceFunctions maps each sort package slice type to the function that
// sorts a plain slice of its element type.
var sortSliceFunctions = map[string]string{
	"Float64Slice": "Float64s",
	"IntSlice": "Ints",
	"StringSlice": "Strings",
}

// NewIneffectiveSortConversionRule constructs the rule for x =
// sort.StringSlice(x) and its int and float64 forms, which do not sort.
func NewIneffectiveSortConversionRule() Rule {
	return ineffectiveSortConversionRule{}
}

func (ineffectiveSortConversionRule) Metadata() Metadata {
	return Metadata{
		ID: "ineffective-sort-conversion",
		Summary: "detects x = sort.StringSlice(x) and its int and float64 forms, which do not sort",
		Documentation: "sort.Float64Slice, sort.IntSlice, and sort.StringSlice are types, not functions. x = sort.StringSlice(x) converts x and assigns it back unchanged, so nothing is sorted. Call sort.Strings(x), sort.Ints(x), or sort.Float64s(x), or slices.Sort(x). Staticcheck reports the same mistake as SA4029.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Fixes: []FixMetadata{
			{
				Name: callSortFunctionFix,
				Description: "replace the assignment with a call to the matching sort function",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only a plain assignment of a variable to the conversion of the same variable is reported, as in Staticcheck. A variable whose type is already the sort type, such as a sort.StringSlice, is not reported.",
			"The fix is a suggestion because it makes the code sort, which it did not do before. It is offered only when the sort package is referred to through its package name.",
		},
		Examples: []Example{
			{
				Title: "Call the sort function",
				Incorrect: "names = sort.StringSlice(names)",
				Correct: "sort.Strings(names)",
			},
		},
	}
}

func (ineffectiveSortConversionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"ineffective-sort-conversion requires an assignment and type information",
		)
	}
	if assignment.Tok != token.ASSIGN || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return nil, nil
	}
	target, ok := assignment.Lhs[0].(*ast.Ident)
	if !ok {
		return nil, nil
	}
	call, ok := assignment.Rhs[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return nil, nil
	}
	argument, ok := call.Args[0].(*ast.Ident)
	if !ok || argument.Name != target.Name {
		return nil, nil
	}
	typeName, sortFunction := sortSliceType(ctx, call.Fun)
	if typeName == "" {
		return nil, nil
	}
	if _, slice := types.Unalias(ctx.Info().TypeOf(target)).(*types.Slice); !slice {
		return nil, nil
	}
	range_, err := ctx.Range(assignment)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "ineffective-sort-conversion",
		Message: fmt.Sprintf(
			"sort.%s is a type, not a function, and %s doesn't sort your values; consider using sort.%s instead",
			typeName,
			types.ExprString(call),
			sortFunction,
		),
		Range: range_,
		Help: fmt.Sprintf("call sort.%s(%s) to sort the slice", sortFunction, target.Name),
	}
	if selector, ok := call.Fun.(*ast.SelectorExpr); ok {
		if packageName, ok := selector.X.(*ast.Ident); ok {
			finding.Fixes = []Fix{
				{
					Name: callSortFunctionFix,
					Safety: FixSuggestion,
					Edits: []Edit{
						{
							Range: range_,
							NewText: packageName.Name +
								"." +
								sortFunction +
								"(" +
								target.Name +
								")",
						},
					},
				},
			}
		}
	}
	return []Finding{finding}, nil
}

// sortSliceType returns the name of the sort package slice type an
// expression names, and the function that sorts a plain slice instead.
func sortSliceType(ctx *TypesContext, expression ast.Expr) (string, string) {
	var name *ast.Ident
	switch expression := expression.(type) {
	case *ast.Ident:
		name = expression
	case *ast.SelectorExpr:
		name = expression.Sel
	default:
		return "", ""
	}
	typeName, ok := ctx.Info().ObjectOf(name).(*types.TypeName)
	if !ok || typeName.Pkg() == nil || typeName.Pkg().Path() != "sort" {
		return "", ""
	}
	sortFunction, found := sortSliceFunctions[typeName.Name()]
	if !found {
		return "", ""
	}
	return typeName.Name(), sortFunction
}
