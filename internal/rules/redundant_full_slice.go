package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type redundantFullSliceRule struct{}

const redundantFullSliceFix = "remove-full-slice"

// NewRedundantFullSliceRule constructs the rule for full slice expressions
// applied to values that are already slices or strings.
func NewRedundantFullSliceRule() Rule {
	return redundantFullSliceRule{}
}

func (redundantFullSliceRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-full-slice",
		Summary: "detects s[:] on a value that is already a slice or string",
		Documentation: "Slicing an array with a[:] produces a slice, but slicing a slice with s[:] returns the same slice, with the same type, pointer, length, and capacity, and slicing a string with s[:] returns the same string. The expression changes nothing and suggests to readers that a copy or a conversion happens.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeSliceExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantFullSliceFix,
				Description: "replace s[:] with s",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Operands whose type is a type parameter are not reported, even when every type in its type set is a slice.",
			"Constant strings are not reported because slicing makes the expression non-constant.",
			"A diagnostic has no automatic fix when removing the slice brackets would discard a comment.",
			"In a chain such as s[:][:], only the innermost redundant slice is reported, so each fix applies without overlapping another; the next run reports the rest.",
		},
		Examples: []Example{
			{
				Title: "Use the slice directly",
				Incorrect: "process(values[:])",
				Correct: "process(values)",
			},
		},
	}
}

func (redundantFullSliceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(*ast.SliceExpr)
	if !ok {
		return nil, fmt.Errorf("redundant-full-slice requires a slice expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-full-slice requires type information")
	}
	if expression.Slice3 || expression.Low != nil || expression.High != nil {
		return nil, nil
	}
	operand, found := ctx.Info().Types[expression.X]
	if !found || operand.Value != nil || !sliceOrStringType(operand.Type) {
		return nil, nil
	}
	if redundantFullSliceOperand(ctx.Info(), expression.X) {
		return nil, nil
	}
	expressionRange, err := ctx.Range(expression)
	if err != nil {
		return nil, err
	}
	operandRange, err := ctx.Range(expression.X)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "redundant-full-slice",
		Message: "slicing a " + sliceOrStringName(operand.Type) + " with [:] has no effect",
		Range: expressionRange,
		Help: "use the operand directly",
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), expressionRange, operandRange) {
		finding.WithheldFixes = commentWithheldFix(
			redundantFullSliceFix,
			"removing the slice brackets would remove comments",
		)
		return []Finding{finding}, nil
	}
	replacement, found := ctx.File().Slice(operandRange)
	if !found {
		return nil, fmt.Errorf("redundant-full-slice operand has an invalid source range")
	}
	finding.Fixes = []Fix{
		{
			Name: redundantFullSliceFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: expressionRange, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}

// redundantFullSliceOperand reports whether the operand is itself a reported
// full slice, so only the innermost expression of a chain is reported and
// the fixes never overlap.
func redundantFullSliceOperand(info *types.Info, operand ast.Expr) bool {
	inner, isSlice := ast.Unparen(operand).(*ast.SliceExpr)
	if !isSlice || inner.Slice3 || inner.Low != nil || inner.High != nil {
		return false
	}
	value, found := info.Types[inner.X]
	return found && value.Value == nil && sliceOrStringType(value.Type)
}

// sliceOrStringType reports whether slicing a value of the type with [:]
// returns the same value, which holds for slices and typed strings but not
// for arrays, pointers to arrays, or type parameters.
func sliceOrStringType(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	if _, isTypeParameter := types.Unalias(type_).(*types.TypeParam); isTypeParameter {
		return false
	}
	switch underlying := type_.Underlying().(type) {
	case *types.Slice:
		return true
	case *types.Basic:
		return underlying.Kind() == types.String
	default:
		return false
	}
}

func sliceOrStringName(type_ types.Type) string {
	if _, isSlice := type_.Underlying().(*types.Slice); isSlice {
		return "slice"
	}
	return "string"
}
