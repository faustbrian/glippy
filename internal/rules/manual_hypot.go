package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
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
		Documentation: "math.Sqrt(x*x + y*y) squares its operands first, so the sum overflows to +Inf once either operand exceeds about 1.3e154 and underflows to zero below about 1.5e-154, even when the true distance is representable. math.Hypot(x, y) scales its operands and returns the correct result across the whole float64 range.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a direct math.Sqrt call whose argument is the sum of exactly two squares is checked; a square is x*x with the same side-effect-free operand on both sides or math.Pow(x, 2).",
			"Operands with calls are skipped, because writing them twice in a product evaluates them twice and math.Hypot would evaluate them once.",
			"No fix is offered because the rewrite changes results for operands near the overflow and underflow limits, which is its purpose but still a numeric behavior change.",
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
	if !isMathFunctionCall(info, call, "Sqrt", 1) {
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
// side-effect-free operand on both sides, or math.Pow(x, 2).
func squaredOperand(info *types.Info, expression ast.Expr) ast.Expr {
	switch value := ast.Unparen(expression).(type) {
	case *ast.BinaryExpr:
		if value.Op != token.MUL || !sameReadOnlyOperand(info, value.X, value.Y) {
			return nil
		}
		return value.X
	case *ast.CallExpr:
		if !isMathFunctionCall(info, value, "Pow", 2) {
			return nil
		}
		exponent := info.Types[value.Args[1]].Value
		if exponent == nil || constant.Compare(exponent, token.NEQ, constant.MakeInt64(2)) {
			return nil
		}
		return value.Args[0]
	default:
		return nil
	}
}

// sameReadOnlyOperand reports whether two expressions are the same
// identifiers, field selections, and literals, so evaluating either once
// gives the value of both.
func sameReadOnlyOperand(info *types.Info, left ast.Expr, right ast.Expr) bool {
	left = ast.Unparen(left)
	right = ast.Unparen(right)
	switch leftValue := left.(type) {
	case *ast.Ident:
		rightValue, ok := right.(*ast.Ident)
		return ok &&
			info.ObjectOf(leftValue) != nil &&
			info.ObjectOf(leftValue) == info.ObjectOf(rightValue)
	case *ast.SelectorExpr:
		rightValue, ok := right.(*ast.SelectorExpr)
		return ok &&
			info.Uses[leftValue.Sel] != nil &&
			info.Uses[leftValue.Sel] == info.Uses[rightValue.Sel] &&
			sameReadOnlyOperand(info, leftValue.X, rightValue.X)
	case *ast.BasicLit:
		rightValue, ok := right.(*ast.BasicLit)
		return ok &&
			leftValue.Kind == rightValue.Kind &&
			leftValue.Value == rightValue.Value
	default:
		return false
	}
}

func isMathFunctionCall(info *types.Info, call *ast.CallExpr, name string, arguments int) bool {
	if len(call.Args) != arguments {
		return false
	}
	var object types.Object
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		object = info.Uses[function]
	case *ast.SelectorExpr:
		object = info.Uses[function.Sel]
	default:
		return false
	}
	return exactPackageFunction(object, "math", name)
}
