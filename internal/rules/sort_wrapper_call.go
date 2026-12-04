package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/go/types/typeutil"
)

type sortWrapperCallRule struct{}

const sortWrapperCallFix = "use-sort-helper"

// sortWrapperHelpers maps each sort package slice wrapper type to the sort
// function that sorts the wrapped slice directly.
var sortWrapperHelpers = map[string]string{
	"IntSlice": "Ints",
	"Float64Slice": "Float64s",
	"StringSlice": "Strings",
}

// NewSortWrapperCallRule constructs the rule for sort.Sort calls on a slice
// converted to sort.IntSlice, sort.Float64Slice or sort.StringSlice.
func NewSortWrapperCallRule() Rule {
	return sortWrapperCallRule{}
}

func (sortWrapperCallRule) Metadata() Metadata {
	return Metadata{
		ID: "sort-wrapper-call",
		Summary: "detects sort.Sort(sort.IntSlice(x)) and its float and string forms",
		Documentation: "sort.Ints, sort.Float64s and sort.Strings sort a slice of ints, float64s or strings in increasing order. Converting the slice to sort.IntSlice, sort.Float64Slice or sort.StringSlice only to pass it to sort.Sort does the same with more ceremony, so the direct helper is easier to read. This is Staticcheck's S1032.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: sortWrapperCallFix,
				Description: "replace sort.Sort(sort.IntSlice(x)) with sort.Ints(x), and likewise for float64s and strings",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"As in Staticcheck, no call is reported in a function whose body, including nested function literals, also calls sort.Sort with any other argument, so a function that sorts several kinds of data keeps one consistent form.",
			"Only a conversion written as a qualified sort.IntSlice, sort.Float64Slice or sort.StringSlice directly as the argument is recognized; dot imports and parenthesized arguments are not reported.",
			"No fix is offered when sort.Sort is called through a dot import, because there is no package qualifier to call the helper through.",
			"A diagnostic has no automatic fix when replacing the call would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Call the sort helper directly",
				Incorrect: "sort.Sort(sort.StringSlice(names))",
				Correct: "sort.Strings(names)",
			},
		},
	}
}

func (sortWrapperCallRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"sort-wrapper-call requires a call expression and type information",
		)
	}
	info := ctx.Info()
	if !isSortSortCall(info, call) {
		return nil, nil
	}
	wrapper, conversion := sortWrapperConversion(info, call.Args[0])
	if wrapper == "" {
		return nil, nil
	}
	if otherSortSortInScope(info, sortWrapperScope(ctx.Syntax(), call)) {
		return nil, nil
	}
	helper := sortWrapperHelpers[wrapper]
	callRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "sort-wrapper-call",
		Message: fmt.Sprintf(
			"should use sort.%s(...) instead of sort.Sort(sort.%s(...))",
			helper,
			wrapper,
		),
		Range: callRange,
		Help: "call sort." + helper + " directly",
	}
	qualifier := sortPackageQualifier(call.Fun)
	if qualifier == "" {
		return []Finding{finding}, nil
	}
	operandRange, operand := nestedSource(ctx, callRange, call, conversion.Args[0])
	if commentsOutsideRetainedRange(ctx.File().Comments(), callRange, operandRange) {
		finding.WithheldFixes = commentWithheldFix(
			sortWrapperCallFix,
			"replacing this call would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: sortWrapperCallFix,
			Safety: FixSafe,
			Edits: []Edit{
				{
					Range: callRange,
					NewText: qualifier + "." + helper + "(" + operand + ")",
				},
			},
		},
	}
	return []Finding{finding}, nil
}

// isSortSortCall reports whether the call is a direct call to the package
// function sort.Sort with one argument. Method expressions such as
// sort.IntSlice.Sort resolve to methods, whose full names differ.
func isSortSortCall(info *types.Info, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	return function != nil && function.FullName() == "sort.Sort" && len(call.Args) == 1
}

// sortWrapperConversion returns the wrapper type name and the conversion
// when the argument is written as sort.IntSlice(x), sort.Float64Slice(x) or
// sort.StringSlice(x). It matches Staticcheck, which only recognizes a
// conversion whose type is a selector expression.
func sortWrapperConversion(info *types.Info, argument ast.Expr) (string, *ast.CallExpr) {
	conversion, _ := argument.(*ast.CallExpr)
	if conversion == nil {
		return "", nil
	}
	selector, _ := conversion.Fun.(*ast.SelectorExpr)
	if selector == nil {
		return "", nil
	}
	typeName, _ := info.Uses[selector.Sel].(*types.TypeName)
	// A qualified identifier that names a type always names a package-level
	// type, so it has a package. A conversion has exactly one argument.
	if typeName == nil || typeName.Pkg().Path() != "sort" {
		return "", nil
	}
	if _, wrapper := sortWrapperHelpers[typeName.Name()]; !wrapper {
		return "", nil
	}
	return typeName.Name(), conversion
}

// sortWrapperScope returns the body of the innermost function that encloses
// the call. Staticcheck judges each function body on its own, and a call is
// reported when any enclosing body qualifies; the innermost body is the
// smallest, so it qualifies whenever an outer one does.
func sortWrapperScope(file *ast.File, call *ast.CallExpr) ast.Node {
	path, _ := astutil.PathEnclosingInterval(file, call.Pos(), call.End())
	var scope ast.Node = file
	for _, enclosing := range path {
		if literal, isLiteral := enclosing.(*ast.FuncLit); isLiteral {
			scope = literal.Body
			break
		}
		if declaration, isDeclaration := enclosing.(*ast.FuncDecl); isDeclaration {
			scope = declaration.Body
			break
		}
	}
	return scope
}

// otherSortSortInScope reports whether the scope calls sort.Sort with an
// argument other than a recognized slice wrapper conversion.
func otherSortSortInScope(info *types.Info, scope ast.Node) bool {
	other := false
	ast.Inspect(
		scope,
		func(node ast.Node) bool {
			if other {
				return false
			}
			call, isCall := node.(*ast.CallExpr)
			if isCall && isSortSortCall(info, call) {
				wrapper, _ := sortWrapperConversion(info, call.Args[0])
				other = wrapper == ""
			}
			return !other
		},
	)
	return other
}

// sortPackageQualifier returns the package name through which sort.Sort is
// called, or "" when it is called through a dot import. The callee is the
// package function sort.Sort, so a selector is a qualified identifier whose
// operand is the package name.
func sortPackageQualifier(function ast.Expr) string {
	selector, _ := ast.Unparen(function).(*ast.SelectorExpr)
	if selector == nil {
		return ""
	}
	return selector.X.(*ast.Ident).Name
}

// nestedSource returns the source range and text of a node nested in an
// outer node whose range is already mapped. Positions within one file differ
// by their byte distance, so the nested range needs no second mapping.
func nestedSource(
	ctx *TypesContext,
	outerRange source.Range,
	outer ast.Node,
	nested ast.Node,
) (source.Range, string) {
	nestedRange := source.Range{
		Start: outerRange.Start + int(nested.Pos() - outer.Pos()),
		End: outerRange.Start + int(nested.End() - outer.Pos()),
	}
	// The outer range is valid, so every range inside it is valid too.
	text, _ := ctx.File().Slice(nestedRange)
	return nestedRange, text
}
