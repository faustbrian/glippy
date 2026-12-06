package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type manualHalfRoundingRule struct{}

// NewManualHalfRoundingRule constructs the rule for float rounding written as
// an integer conversion of x + 0.5 or x - 0.5, which is wrong for one sign.
func NewManualHalfRoundingRule() Rule {
	return manualHalfRoundingRule{}
}

func (manualHalfRoundingRule) Metadata() Metadata {
	return Metadata{
		ID: "manual-half-rounding",
		Summary: "detects rounding written as an integer conversion of x + 0.5, which is wrong for negative values",
		Documentation: "Converting a float to an integer truncates toward zero. Rounding written as int(x + 0.5) therefore rounds half up only for non-negative x: for negative x it rounds -2.7 to -2 and -2.5 to -2, and int(x - 0.5) has the mirror problem for positive x. In percentage, weight and amount calculations, negative values such as refunds, credits and corrections then come out one unit off. The rule reports an integer conversion of a float expression minus 0.5, and of a float expression plus 0.5 unless that expression is known to be non-negative. Use math.Round, which rounds half away from zero for every sign, or an explicit rounding mode on a decimal type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"An operand counts as non-negative only when it is a non-negative constant, a conversion of an unsigned integer, len or cap, or a call to math.Abs, math.Sqrt, math.Exp or math.Hypot; a value that a comparison or the program's domain keeps non-negative, such as a weight or a duration, is reported and needs a reasoned suppression.",
			"Only a constant 0.5, written as a literal or a named constant, directly in the sum is recognized; a variable holding 0.5 is not.",
			"math.Floor(x + 0.5) is not reported: it rounds half toward positive infinity for every sign, which is a consistent rounding mode.",
			"No fix is offered because math.Round rounds half away from zero, which differs from x + 0.5 at exact negative halves, and the right mode is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Round with math.Round",
				Incorrect: "cents := int64(amount*100 + 0.5)",
				Correct: "cents := int64(math.Round(amount * 100))",
			},
		},
	}
}

func (manualHalfRoundingRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"manual-half-rounding requires a call expression and type information",
		)
	}
	info := ctx.Info()
	target, isType := info.Types[call.Fun]
	if !isType || !target.IsType() || len(call.Args) != 1 {
		return nil, nil
	}
	basic, ok := target.Type.Underlying().(*types.Basic)
	if !ok || basic.Info() & types.IsInteger == 0 {
		return nil, nil
	}
	sum, ok := ast.Unparen(call.Args[0]).(*ast.BinaryExpr)
	if !ok || sum.Op != token.ADD && sum.Op != token.SUB {
		return nil, nil
	}
	operand := sum.X
	switch {
	case manualHalfConstant(info, sum.Y):
	case sum.Op == token.ADD && manualHalfConstant(info, sum.X):
		operand = sum.Y
	default:
		return nil, nil
	}
	kind, ok := info.TypeOf(operand).Underlying().(*types.Basic)
	// x + 0.5 rounds correctly for non-negative x; x - 0.5 rounds
	// correctly for no positive x.
	if !ok ||
		kind.Info() & types.IsFloat == 0 ||
		sum.Op == token.ADD && manualHalfNonNegative(info, operand) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "manual-half-rounding",
			Message: fmt.Sprintf(
				"converting %s to %s truncates toward zero, so this rounds %s values the wrong way",
				types.ExprString(sum),
				types.TypeString(target.Type, types.RelativeTo(ctx.Package())),
				map[token.Token]string{
					token.ADD: "negative",
					token.SUB: "positive",
				}[sum.Op],
			),
			Range: range_,
			Help: "use math.Round, which rounds half away from zero for every sign",
		},
	}, nil
}

// manualHalfConstant reports whether an expression is the constant 0.5.
func manualHalfConstant(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	if value == nil || value.Kind() != constant.Float && value.Kind() != constant.Int {
		return false
	}
	exact := constant.ToFloat(value)
	half := constant.MakeFromLiteral("0.5", token.FLOAT, 0)
	return constant.Compare(exact, token.EQL, half)
}

// manualHalfNonNegative reports whether a float expression is known to be
// non-negative.
func manualHalfNonNegative(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if value := info.Types[expression].Value; value != nil {
		return constant.Sign(value) >= 0
	}
	call, ok := expression.(*ast.CallExpr)
	if !ok {
		return false
	}
	if conversion, isType := info.Types[call.Fun]; isType && conversion.IsType() {
		if len(call.Args) != 1 {
			return false
		}
		source, ok := info.TypeOf(call.Args[0]).Underlying().(*types.Basic)
		if ok && source.Info() & types.IsUnsigned != 0 {
			return true
		}
		inner, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
		if !ok {
			return false
		}
		builtin, ok := info.Uses[manualHalfIdentifier(inner.Fun)].(*types.Builtin)
		return ok && (builtin.Name() == "len" || builtin.Name() == "cap")
	}
	function, ok := info.Uses[manualHalfIdentifier(call.Fun)].(*types.Func)
	if !ok || function.Pkg() == nil || function.Pkg().Path() != "math" {
		return false
	}
	switch function.Name() {
	case "Abs", "Sqrt", "Exp", "Hypot":
		return true
	}
	return false
}

func manualHalfIdentifier(expression ast.Expr) *ast.Ident {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return value
	case *ast.SelectorExpr:
		return value.Sel
	}
	return nil
}
