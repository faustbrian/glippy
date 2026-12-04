package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type identicalOperandsRule struct{}

// NewIdenticalOperandsRule constructs the rule for binary operators whose two
// operands are the same expression.
func NewIdenticalOperandsRule() Rule {
	return identicalOperandsRule{}
}

func (identicalOperandsRule) Metadata() Metadata {
	return Metadata{
		ID: "identical-operands",
		Summary: "detects binary operators with the same expression on both sides",
		Documentation: "Comparing, subtracting, dividing, or combining an expression with itself gives a fixed result, such as true for a == a or zero for a - a. Writing the same operand twice usually means one side was copied and not updated. Staticcheck reports the same mistake as SA4000.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only ==, !=, <, <=, >, >=, -, /, %, &, |, ^, &^, &&, and || are checked; + and * on the same operand are meaningful.",
			"Operands are compared by their printed form, so syntactically different spellings of the same value are not reported.",
			"Operands whose type is or may contain a floating-point or complex value are not reported, because x != x is the NaN test and float arithmetic on itself is not constant; untyped float and complex constants, which cannot be NaN, are still reported. Interface operands and type parameters without a float-free type set count as possibly floating-point, and every embedded constraint counts on its own, so [T interface{ comparable; ~int }] is not reported.",
			"Operands that contain a function call other than a type conversion or the len, cap, min, max, real, imag, or complex builtins, or a channel receive, are not reported, because two evaluations can differ.",
			"var _ = T{} == T{} with empty composite literals is not reported, because it asserts at compile time that T is comparable.",
		},
		Examples: []Example{
			{
				Title: "Compare against the intended operand",
				Incorrect: "if left.ID == left.ID {",
				Correct: "if left.ID == right.ID {",
			},
		},
	}
}

func (identicalOperandsRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil || ctx.Syntax() == nil {
		return nil, fmt.Errorf(
			"identical-operands requires a binary expression, syntax, and type information",
		)
	}
	if !identicalOperandsOperator(expression.Op) {
		return nil, nil
	}
	info := ctx.Info()
	if typeMayHoldFloat(info.TypeOf(expression.X), make(map[*types.TypeParam]bool)) ||
		!operandIsRepeatable(info, expression.X) {
		return nil, nil
	}
	left, err := conditionFingerprint(expression.X)
	if err != nil {
		return nil, err
	}
	right, err := conditionFingerprint(expression.Y)
	if err != nil {
		return nil, err
	}
	if left != right || comparableAssertion(ctx.Syntax(), expression) {
		return nil, nil
	}
	range_, err := ctx.Range(expression)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "identical-operands",
			Message: fmt.Sprintf(
				"identical expressions on both sides of the %s operator",
				expression.Op,
			),
			Range: range_,
			Help: "replace one operand with the value it was meant to use",
		},
	}, nil
}

func identicalOperandsOperator(operator token.Token) bool {
	switch operator {
	case token.EQL,
		token.NEQ,
		token.LSS,
		token.LEQ,
		token.GTR,
		token.GEQ,
		token.SUB,
		token.QUO,
		token.REM,
		token.AND,
		token.OR,
		token.XOR,
		token.AND_NOT,
		token.LAND,
		token.LOR:
		return true
	}
	return false
}

// typeMayHoldFloat reports whether a value of the type can be or contain a
// floating-point or complex number, for which an operation on itself is not
// constant. Interfaces and type parameters without type terms may hold any
// dynamic type, so they count as possibly floating-point. A constraint can
// refer to its own type parameter, as in [T interface{ ~[1]T }], so each type
// parameter is expanded once.
func typeMayHoldFloat(value types.Type, visiting map[*types.TypeParam]bool) bool {
	if parameter, isParameter := value.(*types.TypeParam); isParameter {
		if visiting[parameter] {
			return false
		}
		visiting[parameter] = true
		defer delete(visiting, parameter)
		return interfaceMayHoldFloat(
			parameter.Constraint().Underlying().(*types.Interface),
			visiting,
		)
	}
	switch underlying := value.Underlying().(type) {
	case *types.Basic:
		return underlying.Info() & (types.IsFloat | types.IsComplex) != 0 &&
			underlying.Info() & types.IsUntyped == 0
	case *types.Array:
		return typeMayHoldFloat(underlying.Elem(), visiting)
	case *types.Struct:
		for field := range underlying.Fields() {
			if typeMayHoldFloat(field.Type(), visiting) {
				return true
			}
		}
		return false
	case *types.Interface:
		return interfaceMayHoldFloat(underlying, visiting)
	}
	return false
}

// interfaceMayHoldFloat reports whether any type in the interface's type set
// may hold a float. Every term of every embedded union counts, which can only
// over-approximate the intersection the type set really is.
func interfaceMayHoldFloat(constraint *types.Interface, visiting map[*types.TypeParam]bool) bool {
	restricted := false
	for embedded := range constraint.EmbeddedTypes() {
		if union, isUnion := embedded.(*types.Union); isUnion {
			restricted = true
			for index := range union.Len() {
				if typeMayHoldFloat(union.Term(index).Type(), visiting) {
					return true
				}
			}
			continue
		}
		nested, isInterface := embedded.Underlying().(*types.Interface)
		if isInterface && nested.IsMethodSet() {
			continue
		}
		restricted = true
		if typeMayHoldFloat(embedded, visiting) {
			return true
		}
	}
	return !restricted
}

// operandIsRepeatable reports whether evaluating the operand twice must give
// the same value: it contains no function call other than a conversion or a
// pure builtin, and no channel receive.
func operandIsRepeatable(info *types.Info, operand ast.Expr) bool {
	repeatable := true
	ast.Inspect(
		operand,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.CallExpr:
				repeatable = info.Types[current.Fun].IsType() ||
					pureBuiltinCall(info, current)
			case *ast.UnaryExpr:
				repeatable = current.Op != token.ARROW
			}
			return repeatable
		},
	)
	return repeatable
}

func pureBuiltinCall(info *types.Info, call *ast.CallExpr) bool {
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return false
	}
	builtin, ok := info.Uses[identifier].(*types.Builtin)
	if !ok {
		return false
	}
	switch builtin.Name() {
	case "len", "cap", "min", "max", "real", "imag", "complex":
		return true
	}
	return false
}

// comparableAssertion reports whether the comparison is the value of a blank
// variable and compares two empty composite literals, as in
// var _ = T{} == T{}, which asserts at compile time that T is comparable.
func comparableAssertion(file *ast.File, comparison *ast.BinaryExpr) bool {
	if !emptyCompositeLiteral(comparison.X) || !emptyCompositeLiteral(comparison.Y) {
		return false
	}
	found := false
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			specification, ok := node.(*ast.ValueSpec)
			if !ok {
				return !found
			}
			for index, value := range specification.Values {
				if value == comparison {
					found = specification.Names[index].Name == "_"
				}
			}
			return !found
		},
	)
	return found
}

func emptyCompositeLiteral(expression ast.Expr) bool {
	literal, ok := expression.(*ast.CompositeLit)
	return ok && len(literal.Elts) == 0
}
