package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type mismatchedBitWidthRule struct{}

// NewMismatchedBitWidthRule constructs the rule for bit-length arithmetic that
// mixes integer widths.
func NewMismatchedBitWidthRule() Rule {
	return mismatchedBitWidthRule{}
}

func (mismatchedBitWidthRule) Metadata() Metadata {
	return Metadata{
		ID: "mismatched-bit-width",
		Summary: "detects bit-length arithmetic that subtracts leading zeros of a different width",
		Documentation: "Subtracting bits.LeadingZerosN(x) from a width computes the bit length of x only when the width is N. Subtracting it from any other constant width gives a result that is off by the difference, usually after the operand type changed. bits.LenN computes the bit length directly.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a constant integer minus a direct math/bits LeadingZeros8, LeadingZeros16, LeadingZeros32, or LeadingZeros64 call is checked; values computed elsewhere are not followed.",
			"bits.LeadingZeros on uint is reported only for widths other than 32 and 64, and a width that refers to bits.UintSize is skipped, because the uint width depends on the target platform.",
			"No fix is offered because whether the width or the operand type is wrong is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Match the width to the operand",
				Incorrect: "length := 64 - bits.LeadingZeros32(value)",
				Correct: "length := bits.Len32(value)",
			},
		},
	}
}

func (mismatchedBitWidthRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"mismatched-bit-width requires a binary expression and type information",
		)
	}
	if expression.Op != token.SUB {
		return nil, nil
	}
	info := ctx.Info()
	width, ok := constantWidth(info, expression.X)
	if !ok {
		return nil, nil
	}
	function, operandWidth := leadingZerosFunction(info, expression.Y)
	if function == "" || !widthsMismatch(width, operandWidth) {
		return nil, nil
	}
	range_, err := ctx.Range(expression)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "mismatched-bit-width",
			Message: fmt.Sprintf(
				"bits.%s is subtracted from width %d",
				function,
				width,
			),
			Range: range_,
			Help: fmt.Sprintf(
				"use bits.%s for the operand's bit length, or match the width to the operand type",
				strings.Replace(function, "LeadingZeros", "Len", 1),
			),
		},
	}, nil
}

// constantWidth returns the value of a positive integer constant that does not
// refer to the platform-dependent bits.UintSize.
func constantWidth(info *types.Info, expression ast.Expr) (int64, bool) {
	value := info.Types[expression].Value
	if value == nil || value.Kind() != constant.Int || refersToUintSize(info, expression) {
		return 0, false
	}
	width, exact := constant.Int64Val(value)
	if !exact || width <= 0 {
		return 0, false
	}
	return width, true
}

func refersToUintSize(info *types.Info, expression ast.Expr) bool {
	found := false
	ast.Inspect(
		expression,
		func(current ast.Node) bool {
			identifier, ok := current.(*ast.Ident)
			if ok {
				object := info.Uses[identifier]
				if object != nil &&
					object.Pkg() != nil &&
					object.Pkg().Path() == "math/bits" &&
					object.Name() == "UintSize" {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// leadingZerosFunction returns the name and operand width of a direct
// math/bits LeadingZeros call. The width is 0 for the uint form.
func leadingZerosFunction(info *types.Info, expression ast.Expr) (string, int64) {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return "", 0
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return "", 0
	}
	object := info.Uses[selector.Sel]
	for _, candidate := range leadingZerosWidths {
		if exactPackageFunction(object, "math/bits", candidate.name) {
			return candidate.name, candidate.width
		}
	}
	return "", 0
}

var leadingZerosWidths = []struct {
	name string
	width int64
}{
	{"LeadingZeros", 0},
	{"LeadingZeros8", 8},
	{"LeadingZeros16", 16},
	{"LeadingZeros32", 32},
	{"LeadingZeros64", 64},
}

func widthsMismatch(width int64, operandWidth int64) bool {
	if operandWidth == 0 {
		return width != 32 && width != 64
	}
	return width != operandWidth
}
