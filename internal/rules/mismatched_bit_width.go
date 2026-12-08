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
		Documentation: "Subtracting bits.LeadingZerosN(x) from a width computes the bit length of x only when the width is N. Subtracting it from another standard width gives a result that is off by the difference, usually after the operand type changed. bits.LenN computes the bit length directly.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a width of 8, 16, 32, or 64 built from integer literals, arithmetic, and same-package constants with such initializers, minus a direct math/bits LeadingZeros, LeadingZeros8, LeadingZeros16, LeadingZeros32, or LeadingZeros64 call is checked; constants from other packages, iota sequences, and values computed elsewhere are not followed, so no result depends on the target platform's word size.",
			"bits.LeadingZeros on uint is reported only for widths 8 and 16, because the uint width is 32 or 64 depending on the target platform.",
			"A deliberate multi-word bit length, such as 64 - bits.LeadingZeros32(high) for the high word of a 64-bit value, is reported and needs a reasoned suppression.",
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
	width, ok := constantWidth(ctx, expression.X)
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
				"use bits.%s for the operand's bit length, or match the width to the operand type; suppress a deliberate multi-word bit length",
				strings.Replace(function, "LeadingZeros", "Len", 1),
			),
		},
	}, nil
}

// constantWidth returns a standard integer width built only from integer
// literals, arithmetic, and constants of the analyzed package whose explicit
// initializers are built the same way. Constants from other packages are
// rejected because their value can depend on the target platform, as
// bits.UintSize and strconv.IntSize do.
func constantWidth(ctx *TypesContext, expression ast.Expr) (int64, bool) {
	initializers := packageConstantInitializers(ctx)
	if !literalIntegerExpression(ctx, initializers, expression, map[*types.Const]bool{}) {
		return 0, false
	}
	// The literals can still form a float or complex constant, such as the
	// 1 in 1 - x for a float64 x.
	value := constant.ToInt(ctx.Info().Types[expression].Value)
	if value.Kind() != constant.Int {
		return 0, false
	}
	width, exact := constant.Int64Val(value)
	if !exact {
		return 0, false
	}
	switch width {
	case 8, 16, 32, 64:
		return width, true
	default:
		return 0, false
	}
}

// literalIntegerExpression reports whether an expression uses only integer
// literals, arithmetic, and same-package constants with literal initializers,
// so its value is the same on every platform. The visiting set guards against
// malformed constant cycles.
func literalIntegerExpression(
	ctx *TypesContext,
	initializers map[*types.Const]ast.Expr,
	expression ast.Expr,
	visiting map[*types.Const]bool,
) bool {
	switch value := ast.Unparen(expression).(type) {
	case *ast.BasicLit:
		return value.Kind == token.INT
	case *ast.UnaryExpr:
		return (value.Op == token.ADD || value.Op == token.SUB) &&
			literalIntegerExpression(ctx, initializers, value.X, visiting)
	case *ast.BinaryExpr:
		return literalIntegerExpression(ctx, initializers, value.X, visiting) &&
			literalIntegerExpression(ctx, initializers, value.Y, visiting)
	case *ast.Ident:
		object, _ := ctx.Info().Uses[value].(*types.Const)
		initializer := initializers[object]
		if initializer == nil || visiting[object] {
			return false
		}
		visiting[object] = true
		defer delete(visiting, object)
		return literalIntegerExpression(ctx, initializers, initializer, visiting)
	default:
		return false
	}
}

// packageConstantInitializers maps each constant of the analyzed package that
// has its own explicit initializer to that expression. Constants that repeat
// an earlier specification implicitly, as iota sequences do, are omitted.
func packageConstantInitializers(ctx *TypesContext) map[*types.Const]ast.Expr {
	syntax := ctx.PackageSyntax()
	built := syntax.memoized(
		"mismatched-bit-width-constant-initializers",
		func() any {
			initializers := make(map[*types.Const]ast.Expr)
			for index := range syntax.Len() {
				for _, declaration := range syntax.At(index).Decls {
					general, _ := declaration.(*ast.GenDecl)
					if general == nil || general.Tok != token.CONST {
						continue
					}
					for _, specification := range general.Specs {
						values, _ := specification.(*ast.ValueSpec)
						if values == nil ||
							len(values.Values) != len(values.Names) {
							continue
						}
						for position, name := range values.Names {
							if object, ok := ctx.
								Info().
								Defs[name].(*types.Const);
								ok {
								initializers[object] = values.Values[position]
							}
						}
					}
				}
			}
			return initializers
		},
	)
	initializers, _ := built.(map[*types.Const]ast.Expr)
	return initializers
}

// leadingZerosFunction returns the name and operand width of a direct
// math/bits LeadingZeros call. The width is 0 for the uint form.
func leadingZerosFunction(info *types.Info, expression ast.Expr) (string, int64) {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return "", 0
	}
	var object types.Object
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		object = info.Uses[function]
	case *ast.SelectorExpr:
		object = info.Uses[function.Sel]
	default:
		return "", 0
	}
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
		return width == 8 || width == 16
	}
	return width != operandWidth
}
