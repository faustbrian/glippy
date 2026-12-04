package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
)

type errorsNewSprintfRule struct{}

const errorsNewSprintfFix = "use-fmt-errorf"

// NewErrorsNewSprintfRule constructs the rule for errors.New calls whose
// message is formatted with fmt.Sprintf.
func NewErrorsNewSprintfRule() Rule {
	return errorsNewSprintfRule{}
}

func (errorsNewSprintfRule) Metadata() Metadata {
	return Metadata{
		ID: "errors-new-sprintf",
		Summary: "detects errors.New calls whose message is formatted with fmt.Sprintf",
		Documentation: "fmt.Errorf formats its message and returns an error in one call. errors.New(fmt.Sprintf(...)) does the same in two calls and reads as if it were different. Without a %w verb, fmt.Errorf returns the same error, created by errors.New, with the same message. This is Staticcheck's S1028.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: errorsNewSprintfFix,
				Description: "replace errors.New(fmt.Sprintf(...)) with fmt.Errorf(...)",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"The fix is offered only for a constant format without a %w verb or an explicit argument index. fmt.Errorf wraps the operand of %w and prints its message, while fmt.Sprintf prints %!w(...), so a format with %w, or one that is not constant, would change the error.",
			"A diagnostic has no automatic fix when the fix would remove a comment, or when fmt.Sprintf is reached through a dot import. When the fix leaves the errors import unused, the fix coordinator removes it. When unnecessary-sprintf or unnecessary-format also reports the inner fmt.Sprintf call, the two fixes overlap and the fix coordinator applies neither.",
		},
		Examples: []Example{
			{
				Title: "Format the error with fmt.Errorf",
				Incorrect: "return errors.New(fmt.Sprintf(\"user %d not found\", id))",
				Correct: "return fmt.Errorf(\"user %d not found\", id)",
			},
		},
	}
}

func (errorsNewSprintfRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("errors-new-sprintf requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("errors-new-sprintf requires type information")
	}
	if len(call.Args) != 1 || !isStandardFunction(ctx.Info(), call.Fun, "errors", "New") {
		return nil, nil
	}
	inner, isCall := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if !isCall || !isStandardFunction(ctx.Info(), inner.Fun, "fmt", "Sprintf") {
		return nil, nil
	}
	callRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "errors-new-sprintf",
		Message: "errors.New(fmt.Sprintf(...)) can be fmt.Errorf(...)",
		Range: callRange,
		Help: "pass the format and its arguments to fmt.Errorf",
	}
	selector, isSelector := ast.Unparen(inner.Fun).(*ast.SelectorExpr)
	if !isSelector || !errorsNewSprintfFixable(ctx.Info(), inner) {
		return []Finding{finding}, nil
	}
	innerRange, err := ctx.Range(inner)
	if err != nil {
		return nil, err
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), callRange, innerRange) {
		finding.WithheldFixes = commentWithheldFix(
			errorsNewSprintfFix,
			"removing the errors.New call would remove comments",
		)
		return []Finding{finding}, nil
	}
	openRange, err := ctx.PositionRange(call.Pos(), inner.Pos())
	if err != nil {
		return nil, err
	}
	nameRange, err := ctx.Range(selector.Sel)
	if err != nil {
		return nil, err
	}
	closeRange, err := ctx.PositionRange(inner.End(), call.End())
	if err != nil {
		return nil, err
	}
	finding.Fixes = []Fix{
		{
			Name: errorsNewSprintfFix,
			Safety: FixSafe,
			Edits: []Edit{
				{Range: openRange, NewText: ""},
				{Range: nameRange, NewText: "Errorf"},
				{Range: closeRange, NewText: ""},
			},
		},
	}
	return []Finding{finding}, nil
}

// errorsNewSprintfFixable reports whether fmt.Errorf with the arguments of
// the fmt.Sprintf call returns the same error as errors.New: the format must
// be a constant that fmt parses without a %w verb.
func errorsNewSprintfFixable(info *types.Info, inner *ast.CallExpr) bool {
	value := info.Types[inner.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return false
	}
	shape := scanFormat(constant.StringVal(value))
	return shape.known && !shape.wraps
}
