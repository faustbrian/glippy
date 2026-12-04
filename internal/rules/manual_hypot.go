package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type manualHypotRule struct{}

// NewManualHypotRule constructs the rule for square roots of sums of squares
// that math.Hypot computes without overflow.
func NewManualHypotRule() Rule {
	return manualHypotRule{}
}

func (manualHypotRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-hypot",
		Summary: "detects square roots of two squares that math.Hypot computes without overflow",
		Documentation: "math.Sqrt(x*x + y*y) squares its operands first, so the sum overflows to +Inf once either operand exceeds about 1.3e154, and the squares lose precision below about 1.5e-154 and reach zero below about 1.6e-162, even when the true distance is an ordinary float64. math.Hypot(x, y) scales its operands to avoid that intermediate overflow and underflow.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a direct math.Sqrt call whose argument is the sum of exactly two squares is checked; a square is x*x with the same identifier, field selection, or literal on both sides, or math.Pow(x, 2). The math.FMA form math.Sqrt(math.FMA(x, x, y*y)) is not recognized.",
			"Operands other than identifiers, field selections, and literals, such as calls, index expressions, dereferences, and conversions, are skipped conservatively; writing a call twice in a product also evaluates it twice.",
			"An argument that is entirely constant is skipped, because the compiler evaluates it exactly.",
			"No fix is offered because math.Hypot changes results near the overflow and underflow limits, which is its purpose, and can also differ in low-order bits and for infinite and NaN operands; for example math.Hypot(+Inf, NaN) is +Inf where the formula gives NaN.",
		},
		Examples: []Example{
			{
				Title: "Use math.Hypot",
				Incorrect: "distance := math.Sqrt(dx*dx + dy*dy)",
				Correct: "distance := math.Hypot(dx, dy)",
			},
		},
	}
}

func (manualHypotRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"manual-hypot requires a call expression and type information",
		)
	}
	info := ctx.Info()
	if !isMathFunctionCall(info, call, "Sqrt", 1) || info.Types[call.Args[0]].Value != nil {
		return nil, nil
	}
	sum, _ := ast.Unparen(call.Args[0]).(*ast.BinaryExpr)
	if sum == nil || sum.Op != token.ADD {
		return nil, nil
	}
	if squaredOperand(info, sum.X) == nil || squaredOperand(info, sum.Y) == nil {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "manual-hypot",
			Message: "square root of a sum of squares can overflow or underflow",
			Range: range_,
			Help: "use math.Hypot with the two operands",
		},
	}, nil
}

// squaredOperand returns x when the expression is x*x with the same
// identifier, field selection, or literal on both sides, or math.Pow(x, 2).
func squaredOperand(info *types.Info, expression ast.Expr) ast.Expr {
	switch value := ast.Unparen(expression).(type) {
	case *ast.BinaryExpr:
		if value.Op != token.MUL || !sameSquaredOperand(info, value.X, value.Y) {
			return nil
		}
		return value.X
	case *ast.CallExpr:
		if !isMathFunctionCall(info, value, "Pow", 2) {
			return nil
		}
		exponent := info.Types[value.Args[1]].Value
		if exponent == nil || !constantEquals(exponent, 2) {
			return nil
		}
		return value.Args[0]
	default:
		return nil
	}
}

// sameSquaredOperand reports whether two expressions are the same identifiers
// and field selections, or the same literal, so evaluating either once gives
// the value of both.
func sameSquaredOperand(info *types.Info, left ast.Expr, right ast.Expr) bool {
	leftLiteral, leftIsLiteral := ast.Unparen(left).(*ast.BasicLit)
	rightLiteral, rightIsLiteral := ast.Unparen(right).(*ast.BasicLit)
	if leftIsLiteral || rightIsLiteral {
		return leftIsLiteral &&
			rightIsLiteral &&
			leftLiteral.Kind == rightLiteral.Kind &&
			leftLiteral.Value == rightLiteral.Value
	}
	return sameSimpleExpression(info, left, right)
}

func isMathFunctionCall(info *types.Info, call *ast.CallExpr, name string, arguments int) bool {
	if len(call.Args) != arguments {
		return false
	}
	function := directStandardFunction(info, call.Fun, "math")
	return function != nil && function.Name() == name
}
