package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

const moduloByOneID = "modulo-by-one"

type moduloByOneRule struct{}

// NewModuloByOneRule constructs the rule for remainders by the literal 1,
// which are always zero.
func NewModuloByOneRule() Rule {
	return moduloByOneRule{}
}

func (moduloByOneRule) Metadata() Metadata {
	return Metadata{
		ID: moduloByOneID,
		Summary: "detects remainders by the literal 1, which are always zero",
		Documentation: "Every integer divided by one leaves a remainder of zero, so x % 1 and x %= 1 always produce zero. The divisor is usually a typo for another number, such as 10, or the remainder was meant to be taken on another operand. The rule reports a remainder whose divisor is written as the integer literal 1, optionally with a sign or parentheses; a named constant equal to one is left alone because its value may differ between builds. A comparison of such a remainder with a constant is reported here and not again by tautological-comparison. This is Staticcheck's SA4028.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr, NodeAssignStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a divisor written as the literal 1 is reported; a named constant or a computed value equal to one is not, as in Staticcheck.",
			"The x %= 1 assignment is reported too, which Staticcheck does not do.",
			"No fix is offered because the intended divisor is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Divide by the intended number",
				Incorrect: "digit := n % 1",
				Correct: "digit := n % 10",
			},
		},
	}
}

func (moduloByOneRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", moduloByOneID)
	}
	var divisor ast.Expr
	switch value := node.(type) {
	case *ast.BinaryExpr:
		if value.Op != token.REM {
			return nil, nil
		}
		divisor = value.Y
	case *ast.AssignStmt:
		if value.Tok != token.REM_ASSIGN {
			return nil, nil
		}
		divisor = value.Rhs[0]
	default:
		return nil, fmt.Errorf(
			"%s requires a binary expression or an assignment",
			moduloByOneID,
		)
	}
	if !literalOne(ctx.Info(), divisor) {
		return nil, nil
	}
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: moduloByOneID,
			Message: "x % 1 is always zero",
			Range: range_,
			Help: "divide by the intended number, or remove the remainder",
		},
	}, nil
}

// literalOne reports whether an expression is an integer literal with the
// value one, optionally parenthesized or with a unary plus or minus that
// keeps the value one.
func literalOne(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	if value == nil ||
		value.Kind() != constant.Int ||
		constant.Compare(value, token.NEQ, constant.MakeInt64(1)) {
		return false
	}
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.BasicLit:
			return current.Kind == token.INT
		case *ast.UnaryExpr:
			if current.Op != token.ADD && current.Op != token.SUB {
				return false
			}
			expression = current.X
		default:
			return false
		}
	}
}
