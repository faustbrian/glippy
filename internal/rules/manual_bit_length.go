package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type manualBitLengthRule struct{}

const manualBitLengthFix = "use-bits-len"

// NewManualBitLengthRule constructs the rule for bit lengths computed by
// subtracting a leading-zero count from the operand width.
func NewManualBitLengthRule() Rule {
	return manualBitLengthRule{}
}

func (manualBitLengthRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-bit-length",
		Summary: "detects bit lengths computed from a leading-zero count",
		Documentation: "Subtracting bits.LeadingZeros8, LeadingZeros16, LeadingZeros32, or LeadingZeros64 from its operand width computes the minimum number of bits needed to represent the value, which bits.Len8, Len16, Len32, or Len64 returns directly. The math/bits package defines each leading-zero count as the width minus the bit length, so the replacement is exact for every input and names the intent. A fixed width must be written with literals, because a named constant such as bits.UintSize or strconv.IntSize can hold a different value on another platform.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		Fixes: []FixMetadata{
			{
				Name: manualBitLengthFix,
				Description: "replace the subtraction with the matching bits.Len function",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a constant minus a direct math/bits LeadingZeros call written through a package qualifier is recognized; dot imports and counts stored in variables first are not followed.",
			"bits.LeadingZeros on uint is reported only when the width is written as bits.UintSize, because a literal 32 or 64 matches uint only on some platforms.",
			"For the fixed-width functions, a width written with a named constant, such as a local byteWidth constant, is not reported, because named constants can be platform-dependent or declared differently under build tags.",
			"A width that differs from the operand width is a different computation and is left to mismatched-width checks.",
			"A diagnostic has no automatic fix when the replacement would discard a comment outside the counted operand.",
		},
		Examples: []Example{
			{
				Title: "Use the bit length function",
				Incorrect: "width := 8 - bits.LeadingZeros8(value)",
				Correct: "width := bits.Len8(value)",
			},
		},
	}
}

func (manualBitLengthRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("manual-bit-length requires type information")
	}
	subtraction, ok := node.(*ast.BinaryExpr)
	if !ok {
		return nil, fmt.Errorf("manual-bit-length requires a binary expression")
	}
	if subtraction.Op != token.SUB {
		return nil, nil
	}
	info := ctx.Info()
	call, _ := ast.Unparen(subtraction.Y).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return nil, nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil {
		return nil, nil
	}
	qualifier, _ := selector.X.(*ast.Ident)
	if qualifier == nil {
		return nil, nil
	}
	if _, isPackage := info.Uses[qualifier].(*types.PkgName); !isPackage {
		return nil, nil
	}
	lengthName, width := leadingZerosLength(info.Uses[selector.Sel])
	if lengthName == "" || !widthMatches(info, subtraction.X, width) {
		return nil, nil
	}
	subtractionRange, err := ctx.Range(subtraction)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "manual-bit-length",
		Message: fmt.Sprintf(
			"subtracting bits.%s from the operand width computes bits.%s",
			selector.Sel.Name,
			lengthName,
		),
		Range: subtractionRange,
		Help: fmt.Sprintf("use %s.%s directly", qualifier.Name, lengthName),
	}
	operandRange, err := ctx.Range(call.Args[0])
	if err != nil {
		return nil, err
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), subtractionRange, operandRange) {
		finding.WithheldFixes = commentWithheldFix(
			manualBitLengthFix,
			"replacing this subtraction would remove comments",
		)
		return []Finding{finding}, nil
	}
	operand, found := ctx.File().Slice(operandRange)
	if !found {
		return nil, fmt.Errorf("manual-bit-length operand has an invalid source range")
	}
	finding.Fixes = []Fix{
		{
			Name: manualBitLengthFix,
			Safety: FixSafe,
			Edits: []Edit{
				{
					Range: subtractionRange,
					NewText: qualifier.Name +
						"." +
						lengthName +
						"(" +
						operand +
						")",
				},
			},
		},
	}
	return []Finding{finding}, nil
}

// leadingZerosLength returns the bit length function matching a math/bits
// leading-zero function and its operand width in bits. The width is zero for
// bits.LeadingZeros, whose uint operand width is platform-dependent.
func leadingZerosLength(object types.Object) (string, int64) {
	for _, candidate := range
		[]struct {
			leadingZeros string
			length string
			width int64
		}{
			{leadingZeros: "LeadingZeros", length: "Len", width: 0},
			{leadingZeros: "LeadingZeros8", length: "Len8", width: 8},
			{leadingZeros: "LeadingZeros16", length: "Len16", width: 16},
			{leadingZeros: "LeadingZeros32", length: "Len32", width: 32},
			{leadingZeros: "LeadingZeros64", length: "Len64", width: 64},
		} {
		if exactPackageFunction(object, "math/bits", candidate.leadingZeros) {
			return candidate.length, candidate.width
		}
	}
	return "", 0
}

// widthMatches reports whether the minuend is the operand width. A fixed
// width must be written with literals; a zero width requires the
// bits.UintSize constant itself.
func widthMatches(info *types.Info, minuend ast.Expr, width int64) bool {
	if width == 0 {
		selector, _ := ast.Unparen(minuend).(*ast.SelectorExpr)
		if selector == nil {
			return false
		}
		object, _ := info.Uses[selector.Sel].(*types.Const)
		return object != nil &&
			object.Pkg() != nil &&
			object.Pkg().Path() == "math/bits" &&
			object.Name() == "UintSize"
	}
	if !literalConstantExpression(info, minuend) {
		return false
	}
	value := info.Types[minuend].Value
	if value == nil || value.Kind() != constant.Int {
		return false
	}
	number, exact := constant.Int64Val(value)
	return exact && number == width
}

// literalConstantExpression reports whether an expression is built only from
// basic literals, operators, parentheses, and conversions. Named constants
// are excluded because their value can depend on the target platform, as
// bits.UintSize and strconv.IntSize do, or on build-tagged declarations.
func literalConstantExpression(info *types.Info, expression ast.Expr) bool {
	switch value := expression.(type) {
	case *ast.BasicLit:
		return true
	case *ast.ParenExpr:
		return literalConstantExpression(info, value.X)
	case *ast.UnaryExpr:
		return literalConstantExpression(info, value.X)
	case *ast.BinaryExpr:
		return literalConstantExpression(info, value.X) &&
			literalConstantExpression(info, value.Y)
	case *ast.CallExpr:
		return len(value.Args) == 1 &&
			info.Types[value.Fun].IsType() &&
			literalConstantExpression(info, value.Args[0])
	default:
		return false
	}
}
