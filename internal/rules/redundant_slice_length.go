package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

const (
	redundantSliceLengthID = "redundant-slice-length"
	redundantSliceLengthFix = "remove-slice-length"
)

type redundantSliceLengthRule struct{}

// NewRedundantSliceLengthRule constructs the rule for slice expressions
// whose high index is the length of the sliced value.
func NewRedundantSliceLengthRule() Rule {
	return redundantSliceLengthRule{}
}

func (redundantSliceLengthRule) Metadata() Metadata {
	return Metadata{
		ID: redundantSliceLengthID,
		Summary: "detects s[a:len(s)], which is s[a:]",
		Documentation: "The high index of a slice expression defaults to the length of the sliced value, so s[a:len(s)] and s[a:] are the same expression. Spelling out len(s) adds a second mention of s that a later edit can get out of step with. The rule reports a two-index slice expression whose high index is len of the same variable that is sliced, and its fix removes the high index. This is Staticcheck's S1010; gofmt -s makes the same rewrite.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSliceExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantSliceLengthFix,
				Description: "remove the high index that equals the length",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a sliced variable written as a plain identifier is reported, as in Staticcheck; s.f[a:len(s.f)] and other expressions are not.",
			"Three-index slices are not reported, because their high index cannot be omitted.",
			"A diagnostic has no automatic fix when removing the high index would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Leave out the default high index",
				Incorrect: "tail := values[1:len(values)]",
				Correct: "tail := values[1:]",
			},
		},
	}
}

func (redundantSliceLengthRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(*ast.SliceExpr)
	if !ok {
		return nil, fmt.Errorf("%s requires a slice expression", redundantSliceLengthID)
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", redundantSliceLengthID)
	}
	if expression.Slice3 || !lengthOfSlicedVariable(ctx.Info(), expression) {
		return nil, nil
	}
	highRange, err := ctx.Range(expression.High)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: redundantSliceLengthID,
		Message: "should omit second index in slice, s[a:len(s)] is identical to s[a:]",
		Range: highRange,
		Help: "remove len(" +
			expression.X.(*ast.Ident).Name +
			") from the slice expression",
	}
	if rangeContainsComment(ctx.File().Comments(), highRange) {
		finding.WithheldFixes = commentWithheldFix(
			redundantSliceLengthFix,
			"removing the high index would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: redundantSliceLengthFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: highRange, NewText: ""}},
		},
	}
	return []Finding{finding}, nil
}

// lengthOfSlicedVariable reports whether a slice expression slices a
// variable named by an identifier and its high index is the builtin len of
// that same variable.
func lengthOfSlicedVariable(info *types.Info, expression *ast.SliceExpr) bool {
	sliced, isIdentifier := expression.X.(*ast.Ident)
	call, isCall := expression.High.(*ast.CallExpr)
	if !isIdentifier || !isCall || len(call.Args) != 1 {
		return false
	}
	function, isFunction := call.Fun.(*ast.Ident)
	if !isFunction {
		return false
	}
	if builtin, isBuiltin := info.Uses[function].(*types.Builtin);
		!isBuiltin || builtin.Name() != "len" {
		return false
	}
	argument, isArgument := call.Args[0].(*ast.Ident)
	object := info.Uses[sliced]
	return isArgument && object != nil && info.Uses[argument] == object
}
