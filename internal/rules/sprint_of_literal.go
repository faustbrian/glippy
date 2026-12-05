package rules

import (
	"fmt"
	"go/ast"
	"go/token"

	"golang.org/x/tools/go/ast/astutil"
)

type sprintOfLiteralRule struct{}

const sprintOfLiteralFix = "use-string-literal"

// NewSprintOfLiteralRule constructs the rule for fmt.Sprint calls whose only
// argument is a string literal.
func NewSprintOfLiteralRule() Rule {
	return sprintOfLiteralRule{}
}

func (sprintOfLiteralRule) Metadata() Metadata {
	return Metadata{
		ID: "sprint-of-literal",
		Summary: "detects fmt.Sprint calls whose only argument is a string literal",
		Documentation: "fmt.Sprint with a single string operand returns that string unchanged. Called with a string literal, it only adds a call and the formatting machinery around a value already written in the source. It covers the fmt.Sprint form of Staticcheck's S1039; unnecessary-format covers the fmt.Sprintf form.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle, CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: sprintOfLiteralFix,
				Description: "replace fmt.Sprint(\"text\") with \"text\"",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a call to the standard library fmt.Sprint whose single argument is a string literal, possibly parenthesized, is reported, as in Staticcheck. String variables and constants are not reported, because fmt.Sprint(s) is sometimes used to copy a substring.",
			"The literal is a constant while the call is not, so in a few places the replacement could stop compiling, for example as a duplicate switch case or map key, or indexed out of range. The fix is offered only when the call is an assigned or declared value, a return result, a send value, an argument to a function call other than a built-in or a conversion, or a composite literal element value; elsewhere the call is reported without a fix.",
			"A call through a dot import of fmt is reported without a fix, because the fix coordinator does not remove a dot import the fix could leave unused.",
			"The fix is withheld when replacing the call would remove a comment.",
		},
		Examples: []Example{
			{
				Title: "Use the literal directly",
				Incorrect: "label := fmt.Sprint(\"ready\")",
				Correct: "label := \"ready\"",
			},
		},
	}
}

func (sprintOfLiteralRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("sprint-of-literal requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("sprint-of-literal requires type information")
	}
	if len(call.Args) != 1 || !isStandardFunction(ctx.Info(), call.Fun, "fmt", "Sprint") {
		return nil, nil
	}
	literal, isLiteral := ast.Unparen(call.Args[0]).(*ast.BasicLit)
	if !isLiteral || literal.Kind != token.STRING {
		return nil, nil
	}
	callRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "string-literal",
		Message: "fmt.Sprint returns this string literal unchanged",
		Range: callRange,
		Help: "use the string literal directly",
	}
	if dotImportedCall(call.Fun) || !constantStringFixable(ctx, call) {
		return []Finding{finding}, nil
	}
	literalRange, err := ctx.Range(literal)
	if err != nil {
		return nil, err
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), callRange, literalRange) {
		finding.WithheldFixes = commentWithheldFix(
			sprintOfLiteralFix,
			"replacing this call would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: sprintOfLiteralFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: callRange, NewText: literal.Value}},
		},
	}
	return []Finding{finding}, nil
}

// constantStringFixable reports whether the call sits where a constant
// string compiles and behaves exactly like the string the call returns.
// Elsewhere a constant can be a duplicate switch case or map key, an
// out-of-range constant index, or make len a constant.
func constantStringFixable(ctx *TypesContext, call *ast.CallExpr) bool {
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), call.Pos(), call.End())
	var child ast.Node = call
	index := 1
	for index < len(path) {
		if _, parenthesized := path[index].(*ast.ParenExpr); !parenthesized {
			break
		}
		child = path[index]
		index++
	}
	switch parent := path[index].(type) {
	case *ast.AssignStmt, *ast.ValueSpec, *ast.ReturnStmt, *ast.SendStmt, *ast.CompositeLit:
		return true
	case *ast.KeyValueExpr:
		return parent.Value == child
	case *ast.CallExpr:
		callee := ctx.Info().Types[parent.Fun]
		return !callee.IsBuiltin() && !callee.IsType()
	default:
		return false
	}
}
