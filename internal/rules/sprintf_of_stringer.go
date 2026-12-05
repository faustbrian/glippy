package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
)

type sprintfOfStringerRule struct{}

const sprintfOfStringerFix = "call-string-method"

// NewSprintfOfStringerRule constructs the rule for fmt.Sprintf("%s", x)
// calls whose argument implements fmt.Stringer.
func NewSprintfOfStringerRule() Rule {
	return sprintfOfStringerRule{}
}

func (sprintfOfStringerRule) Metadata() Metadata {
	return Metadata{
		ID: "sprintf-of-stringer",
		Summary: "detects fmt.Sprintf(\"%s\", x) calls where x has a String method",
		Documentation: "fmt.Sprintf with the exact format %s and one argument that implements fmt.Stringer prints the result of the argument's String method. Calling String directly says the same thing without the formatting machinery. It covers the fmt.Stringer form of Staticcheck's S1025; unnecessary-sprintf covers the string and byte-slice forms.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle, CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: sprintfOfStringerFix,
				Description: "replace fmt.Sprintf(\"%s\", x) with x.String()",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only the standard library fmt.Sprintf function with one compile-time %s format and one argument is checked. Arguments that implement fmt.Formatter, reflect.Value, and type parameters are not reported, as in Staticcheck. Unlike Staticcheck, a spread argument list and generated files are not reported.",
			"An argument that also implements error is reported without a fix: fmt prints its Error method for %s, so x.String() could return different text. Staticcheck offers the String fix there.",
			"Arguments whose static type is an interface or a pointer are reported without a fix, because the value may be nil, or its dynamic type may implement error or fmt.Formatter, and fmt then prints something else instead of calling String.",
			"The fix is a suggestion rather than a safe fix because fmt recovers a panic inside String and prints it, while a direct call lets the panic propagate.",
			"A call through a dot import of fmt is reported without a fix, because the fix coordinator does not remove a dot import the fix could leave unused.",
			"The suggestion is withheld when replacing the call would remove a comment.",
		},
		Examples: []Example{
			{
				Title: "Call the String method",
				Incorrect: "text := fmt.Sprintf(\"%s\", status)",
				Correct: "text := status.String()",
			},
		},
	}
}

func (sprintfOfStringerRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("sprintf-of-stringer requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("sprintf-of-stringer requires type information")
	}
	info := ctx.Info()
	if len(call.Args) != 2 ||
		call.Ellipsis.IsValid() ||
		!isStandardFunction(info, call.Fun, "fmt", "Sprintf") {
		return nil, nil
	}
	format := info.Types[call.Args[0]].Value
	if format == nil || format.Kind() != constant.String || constant.StringVal(format) != "%s" {
		return nil, nil
	}
	argument := call.Args[1]
	argumentType := info.TypeOf(argument)
	fmtPackage := standardFunctionPackage(info, call.Fun)
	if !reportedStringer(fmtPackage, argumentType) {
		return nil, nil
	}
	callRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "string-method",
		Message: "fmt.Sprintf with %s only calls this value's String method",
		Range: callRange,
		Help: "call the String method directly",
	}
	if !stringerFixPreservesOutput(argumentType) || dotImportedCall(call.Fun) {
		return []Finding{finding}, nil
	}
	argumentRange, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), callRange, argumentRange) {
		finding.WithheldFixes = commentWithheldFix(
			sprintfOfStringerFix,
			"replacing this formatting call would remove comments",
		)
		return []Finding{finding}, nil
	}
	argumentSource, found := ctx.File().Slice(argumentRange)
	if !found {
		return nil, fmt.Errorf("sprintf-of-stringer argument has an invalid source range")
	}
	finding.Fixes = []Fix{
		{
			Name: sprintfOfStringerFix,
			Safety: FixSuggestion,
			Edits: []Edit{
				{
					Range: callRange,
					NewText: selectorOperand(argument, argumentSource) +
						".String()",
				},
			},
		},
	}
	return []Finding{finding}, nil
}

// standardFunctionPackage returns the package of the function a call names.
// The caller has already checked that the expression names a function.
func standardFunctionPackage(info *types.Info, expression ast.Expr) *types.Package {
	expression = ast.Unparen(expression)
	if selector, isSelector := expression.(*ast.SelectorExpr); isSelector {
		return info.ObjectOf(selector.Sel).Pkg()
	}
	return info.ObjectOf(expression.(*ast.Ident)).Pkg()
}

// reportedStringer reports whether Staticcheck's S1025 String branch reports
// an argument of the type: it implements fmt.Stringer, is not a type
// parameter or reflect.Value, and does not implement fmt.Formatter.
func reportedStringer(fmtPackage *types.Package, type_ types.Type) bool {
	if _, parameter := types.Unalias(type_).(*types.TypeParam); parameter {
		return false
	}
	if named, isNamed := types.Unalias(type_).(*types.Named);
		isNamed &&
			named.Obj().Pkg() != nil &&
			named.Obj().Pkg().Path() == "reflect" &&
			named.Obj().Name() == "Value" {
		return false
	}
	if hasFormatMethod(type_) {
		return false
	}
	return types.Implements(type_, fmtInterface(fmtPackage, "Stringer"))
}

// hasFormatMethod mirrors Staticcheck's formatter test: the method set has a
// Format method with two parameters and no results.
func hasFormatMethod(type_ types.Type) bool {
	selection := types.NewMethodSet(type_).Lookup(nil, "Format")
	if selection == nil {
		return false
	}
	signature := selection.Type().(*types.Signature)
	return signature.Params().Len() == 2 && signature.Results().Len() == 0
}

// stringerFixPreservesOutput reports whether fmt is certain to print the
// String result for a value of the type: the type is neither an interface
// nor a pointer, so the value is never nil and its dynamic type is fixed,
// and it does not implement error, which fmt prefers over String.
func stringerFixPreservesOutput(type_ types.Type) bool {
	switch type_.Underlying().(type) {
	case *types.Interface, *types.Pointer:
		return false
	}
	errorType := types.Universe.Lookup("error").Type().Underlying().(*types.Interface)
	return !types.Implements(type_, errorType)
}

func fmtInterface(fmtPackage *types.Package, name string) *types.Interface {
	return fmtPackage.Scope().Lookup(name).Type().Underlying().(*types.Interface)
}

// selectorOperand returns source text that can be followed by a selector.
// An operand that is not a primary expression is parenthesized, and so is
// one whose leftmost operand is a composite literal, so the result also
// parses in an if, for, or switch header.
func selectorOperand(expression ast.Expr, text string) string {
	if _, parenthesized := expression.(*ast.ParenExpr); parenthesized {
		return text
	}
	switch expression.(type) {
	case *ast.Ident,
		*ast.SelectorExpr,
		*ast.CallExpr,
		*ast.IndexExpr,
		*ast.IndexListExpr,
		*ast.SliceExpr,
		*ast.TypeAssertExpr:
		if !startsWithCompositeLiteral(expression) {
			return text
		}
	}
	return "(" + text + ")"
}

// startsWithCompositeLiteral reports whether the leftmost operand of a
// primary expression chain is a composite literal, which an if, for, or
// switch header would read as the start of its block.
func startsWithCompositeLiteral(expression ast.Expr) bool {
	for {
		switch current := expression.(type) {
		case *ast.CompositeLit:
			return true
		case *ast.SelectorExpr:
			expression = current.X
		case *ast.CallExpr:
			expression = current.Fun
		case *ast.IndexExpr:
			expression = current.X
		case *ast.IndexListExpr:
			expression = current.X
		case *ast.SliceExpr:
			expression = current.X
		case *ast.TypeAssertExpr:
			expression = current.X
		default:
			return false
		}
	}
}

// dotImportedCall reports whether the callee is named without a package
// qualifier, which for a standard library function means a dot import.
func dotImportedCall(function ast.Expr) bool {
	_, isIdent := ast.Unparen(function).(*ast.Ident)
	return isIdent
}
