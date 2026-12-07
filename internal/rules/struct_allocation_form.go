package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ast/astutil"
)

const (
	structAllocationFormID = "struct-allocation-form"
	rewriteStructAllocationFix = "rewrite-struct-allocation"
)

type structAllocationFormRule struct{}

// NewStructAllocationFormRule constructs the restriction rule that keeps one
// spelling for allocating a zero struct: &T{} or new(T).
func NewStructAllocationFormRule() Rule {
	return structAllocationFormRule{}
}

func (structAllocationFormRule) Metadata() Metadata {
	preferNew := BooleanOption(false)
	return Metadata{
		ID: structAllocationFormID,
		Summary: "detects a zero struct allocated with the spelling the project does not use, new(T) or &T{}",
		Documentation: "new(T) and &T{} both allocate a zero T and return its address. The Uber style guide asks for &T{} so that zero and non-zero struct allocations look alike, while the Google style guide accepts either, so this restriction rule lets a project pick one. By default it reports new(T) for a struct type T and suggests &T{}; with prefer-new it reports an empty &T{} for a struct type and suggests new(T). Non-struct types are not reported, because &T{} does not exist for them.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr, NodeUnaryExpr},
		Categories: []Category{CategoryStyle},
		Options: []OptionMetadata{
			{
				Name: "prefer-new",
				Summary: "report an empty &T{} and suggest new(T), instead of the reverse",
				Kind: OptionBoolean,
				Default: &preferNew,
			},
		},
		Fixes: []FixMetadata{
			{
				Name: rewriteStructAllocationFix,
				Description: "rewrite the allocation in the preferred spelling",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only struct types, including named types, aliases and struct literals, are reported, and new with a value argument, as in new(f()), is not; arrays, which also accept &T{}, are left alone, as are type parameters.",
			"A composite literal with any element is not an allocation of the zero value and is never reported.",
			"No fix is offered inside the argument of len or cap, where one spelling can make the result a constant and the other not, when the prefer-new fix would write new where the name means something else, or when the expression contains a comment. In the header of an if, for or switch statement, the fix to &T{} is parenthesized, which the parser needs.",
		},
		Examples: []Example{
			{
				Title: "Allocate the zero struct with a composite literal",
				Incorrect: "client := new(Client)",
				Correct: "client := &Client{}",
			},
		},
	}
}

func (structAllocationFormRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, isCall := node.(*ast.CallExpr)
	unary, isUnary := node.(*ast.UnaryExpr)
	if !isCall && !isUnary {
		return nil, fmt.Errorf(
			"%s requires a call or unary expression",
			structAllocationFormID,
		)
	}
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil {
		return nil, fmt.Errorf("%s requires type information", structAllocationFormID)
	}
	preferNew, _ := ctx.BooleanOption("prefer-new")
	var typeExpression ast.Expr
	var whole ast.Expr
	if isCall {
		if preferNew ||
			!builtinNewCall(ctx.Info(), call) ||
			!ctx.Info().Types[call.Args[0]].IsType() {
			return nil, nil
		}
		typeExpression, whole = ast.Unparen(call.Args[0]), call
	} else {
		literal, ok := ast.Unparen(unary.X).(*ast.CompositeLit)
		if !preferNew ||
			unary.Op != token.AND ||
			!ok ||
			literal.Type == nil ||
			len(literal.Elts) != 0 {
			return nil, nil
		}
		typeExpression, whole = literal.Type, unary
	}
	type_ := ctx.Info().TypeOf(typeExpression)
	if _, ok := type_.(*types.TypeParam); ok || type_ == nil {
		return nil, nil
	}
	if _, ok := type_.Underlying().(*types.Struct); !ok {
		return nil, nil
	}
	ranges, err := typedNodeRanges(ctx, typeExpression, whole)
	if err != nil {
		return nil, err
	}
	text := ctx.File().Bytes()
	typeText := string(text[ranges[0].Start:ranges[0].End])
	original := string(text[ranges[1].Start:ranges[1].End])
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), whole.Pos(), whole.End())
	replacement := "&" + typeText + "{}"
	if preferNew {
		replacement = "new(" + typeText + ")"
	} else if inControlClauseHeader(path) {
		replacement = "(" + replacement + ")"
	}
	finding := Finding{
		MessageKey: structAllocationFormID,
		Message: fmt.Sprintf(
			"allocate the zero struct with %s instead of %s",
			preferredAllocation(typeText, preferNew),
			preferredAllocation(typeText, !preferNew),
		),
		Range: ranges[1],
		Help: "use the allocation spelling the project prefers",
	}
	// The rewrite is withheld where it changes meaning: inside len or cap,
	// where one spelling can make the result a constant and the other not,
	// and where the name new does not mean the predeclared function.
	if insideLengthCall(ctx.Info(), path) {
		finding.WithheldFixes = semanticsWithheldFix(
			rewriteStructAllocationFix,
			"rewriting inside len or cap changes constness",
		)
		return []Finding{finding}, nil
	}
	if preferNew && !newIsPredeclared(ctx, whole) {
		finding.WithheldFixes = semanticsWithheldFix(
			rewriteStructAllocationFix,
			"new does not name the predeclared function",
		)
		return []Finding{finding}, nil
	}
	if rangeContainsComment(ctx.File().Comments(), ranges[1]) {
		finding.WithheldFixes = commentWithheldFix(
			rewriteStructAllocationFix,
			"rewriting " + original + " would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: rewriteStructAllocationFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: ranges[1], NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

// preferredAllocation spells the allocation of a zero typeText as new(T)
// when useNew is set and as &T{} otherwise.
func preferredAllocation(typeText string, useNew bool) string {
	if useNew {
		return "new(" + typeText + ")"
	}
	return "&" + typeText + "{}"
}

// builtinNewCall reports whether call is a one-argument call of the
// predeclared new.
func builtinNewCall(info *types.Info, call *ast.CallExpr) bool {
	function, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok || len(call.Args) != 1 {
		return false
	}
	builtin, ok := info.Uses[function].(*types.Builtin)
	return ok && builtin.Name() == "new"
}

// newIsPredeclared reports whether the name new, written at the position of
// expression, resolves to the predeclared function.
func newIsPredeclared(ctx *TypesContext, expression ast.Expr) bool {
	scope := ctx.Package().Scope().Innermost(expression.Pos())
	_, object := scope.LookupParent("new", expression.Pos())
	return object == types.Universe.Lookup("new")
}

// semanticsWithheldFix records a fix withheld because the rewrite would
// change what the code means at this site.
func semanticsWithheldFix(name, message string) []WithheldFix {
	return []WithheldFix{{Name: name, Reason: FixWithheldSemantics, Message: message}}
}
