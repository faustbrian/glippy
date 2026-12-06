package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/ast/astutil"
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
		Documentation: "Converting a float to an integer truncates toward zero. Rounding written as int(x + 0.5) therefore rounds half up only for non-negative x: for negative x it rounds -2.7 to -2 and -2.5 to -2, and int(x - 0.5) has the mirror problem for positive x from 0.5 up. In percentage, weight and amount calculations, negative values such as refunds, credits and corrections then come out one unit off. The rule reports an integer conversion of a float expression plus 0.5 unless the expression is known to be non-negative, and of a float expression minus 0.5 unless it is known to be non-positive; an enclosing if that checks the expression's sign against zero, as in the idiom that adds 0.5 for x >= 0 and subtracts it otherwise, counts as known. Use math.Round, which rounds half away from zero for every sign, or an explicit rounding mode on a decimal type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"An operand of x + 0.5 counts as non-negative when it is a non-negative constant, a conversion of an unsigned integer, len or cap, or a call to math.Abs, math.Sqrt, math.Exp or math.Hypot; the operand of either form counts as having the right sign when an enclosing if compares it with zero, in its body or, for the whole condition, its else branch. A value that an early return or the program's domain keeps non-negative, such as a weight or a duration, is reported and needs a reasoned suppression.",
			"A sign check counts only for an operand built from names, selectors, constants and arithmetic that refer to the same variables and fields in the check and the sum, when the branch doesn't assign, increment or range into any of them, nothing in the file takes the address of one, and the conversion isn't inside a function literal; a change to a field through another pointer or another goroutine is not seen.",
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
	// x + 0.5 rounds half up for non-negative x, and x - 0.5 rounds half
	// down for non-positive x.
	if !ok ||
		kind.Info() & types.IsFloat == 0 ||
		sum.Op == token.ADD && manualHalfNonNegative(info, operand) ||
		manualHalfSignChecked(info, ctx.Syntax(), call, operand, sum.Op == token.ADD) {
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

// manualHalfSignChecked reports whether the conversion runs only inside an
// if that checks the operand's sign: for x + 0.5 the body of if x >= 0 or
// if x > 0, or the else of if x < 0 or if x <= 0; for x - 0.5 the mirror
// cases. That is the sign-split idiom, which rounds correctly. A condition
// counts when it is the whole if condition or a conjunct of && in it, and
// the operand is built only from names, selectors, constants and
// arithmetic.
func manualHalfSignChecked(
	info *types.Info,
	file *ast.File,
	call *ast.CallExpr,
	operand ast.Expr,
	nonNegative bool,
) bool {
	if !manualHalfPure(operand) {
		return false
	}
	path, _ := astutil.PathEnclosingInterval(file, call.Pos(), call.End())
	for index := 1; index < len(path); index++ {
		// A check outside a function literal says nothing about when the
		// literal runs.
		if _, literal := path[index].(*ast.FuncLit); literal {
			return false
		}
		conditional, ok := path[index].(*ast.IfStmt)
		if !ok {
			continue
		}
		var holds bool
		switch path[index - 1] {
		case conditional.Body:
			holds = true
		case conditional.Else:
			holds = false
		default:
			continue
		}
		conditions := []ast.Expr{conditional.Cond}
		if !holds {
			// Only the whole condition is false in the else branch.
			conditions = conditions[:1]
		} else {
			conditions = manualHalfConjuncts(conditional.Cond)
		}
		for _, condition := range conditions {
			comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
			if !ok {
				continue
			}
			op := comparison.Op
			var subject, bound ast.Expr = comparison.X, comparison.Y
			if manualHalfSame(info, comparison.Y, operand) {
				subject, bound = comparison.Y, comparison.X
				op = map[token.Token]token.Token{
					token.LSS: token.GTR,
					token.LEQ: token.GEQ,
					token.GTR: token.LSS,
					token.GEQ: token.LEQ,
				}[op]
			}
			value := info.Types[bound].Value
			if !manualHalfSame(info, subject, operand) ||
				value == nil ||
				constant.Sign(value) != 0 ||
				manualHalfChanged(
					info,
					path[index - 1],
					path[len(path) - 1],
					operand,
				) {
				continue
			}
			if !holds {
				op = map[token.Token]token.Token{
					token.LSS: token.GEQ,
					token.LEQ: token.GTR,
					token.GTR: token.LEQ,
					token.GEQ: token.LSS,
				}[op]
			}
			switch {
			case nonNegative && (op == token.GEQ || op == token.GTR),
				!nonNegative && (op == token.LEQ || op == token.LSS):
				return true
			}
		}
	}
	return false
}

// manualHalfSame reports whether two pure expressions read the same
// variables, fields and constants in the same shape.
func manualHalfSame(info *types.Info, left, right ast.Expr) bool {
	switch first := ast.Unparen(left).(type) {
	case *ast.Ident:
		second, ok := ast.Unparen(right).(*ast.Ident)
		return ok && info.Uses[first] != nil && info.Uses[first] == info.Uses[second]
	case *ast.BasicLit:
		second, ok := ast.Unparen(right).(*ast.BasicLit)
		return ok && first.Kind == second.Kind && first.Value == second.Value
	case *ast.SelectorExpr:
		second, ok := ast.Unparen(right).(*ast.SelectorExpr)
		return ok &&
			info.Uses[first.Sel] == info.Uses[second.Sel] &&
			manualHalfSame(info, first.X, second.X)
	case *ast.BinaryExpr:
		second, ok := ast.Unparen(right).(*ast.BinaryExpr)
		return ok &&
			first.Op == second.Op &&
			manualHalfSame(info, first.X, second.X) &&
			manualHalfSame(info, first.Y, second.Y)
	case *ast.UnaryExpr:
		second, ok := ast.Unparen(right).(*ast.UnaryExpr)
		return ok && first.Op == second.Op && manualHalfSame(info, first.X, second.X)
	}
	return false
}

// manualHalfChanged reports whether the branch assigns or increments a
// variable the operand reads, or ranges into it, anywhere in the branch,
// since a loop can run the change before the conversion again, or whether
// the file takes the variable's address, which lets any call change it.
func manualHalfChanged(info *types.Info, branch ast.Node, file ast.Node, operand ast.Expr) bool {
	read := make(map[types.Object]bool)
	ast.Inspect(
		operand,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok && info.Uses[identifier] != nil {
				read[info.Uses[identifier]] = true
			}
			return true
		},
	)
	root := func(expression ast.Expr) types.Object {
		for {
			switch value := ast.Unparen(expression).(type) {
			case *ast.Ident:
				return info.ObjectOf(value)
			case *ast.SelectorExpr:
				expression = value.X
			case *ast.StarExpr:
				expression = value.X
			default:
				return nil
			}
		}
	}
	changed := false
	mark := func(targets ...ast.Expr) {
		for _, target := range targets {
			if target != nil && read[root(target)] {
				changed = true
			}
		}
	}
	ast.Inspect(
		branch,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				mark(value.Lhs...)
			case *ast.IncDecStmt:
				mark(value.X)
			case *ast.RangeStmt:
				if value.Tok == token.ASSIGN {
					mark(value.Key, value.Value)
				}
			}
			return !changed
		},
	)
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if value, ok := node.(*ast.UnaryExpr); ok && value.Op == token.AND {
				mark(value.X)
			}
			return !changed
		},
	)
	return changed
}

// manualHalfConjuncts splits a condition at &&.
func manualHalfConjuncts(condition ast.Expr) []ast.Expr {
	binary, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok || binary.Op != token.LAND {
		return []ast.Expr{condition}
	}
	return append(manualHalfConjuncts(binary.X), manualHalfConjuncts(binary.Y)...)
}

// manualHalfPure reports whether an expression is built only from names,
// selectors, constants and arithmetic, so writing it twice reads the same
// value.
func manualHalfPure(expression ast.Expr) bool {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.SelectorExpr:
		return manualHalfPure(value.X)
	case *ast.BinaryExpr:
		return manualHalfPure(value.X) && manualHalfPure(value.Y)
	case *ast.UnaryExpr:
		return value.Op == token.SUB && manualHalfPure(value.X)
	}
	return false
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
	// A conversion always has exactly one argument.
	if conversion, isType := info.Types[call.Fun]; isType && conversion.IsType() {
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
