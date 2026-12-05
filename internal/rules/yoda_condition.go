package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

type yodaConditionRule struct{}

const swapYodaOperandsFix = "swap-yoda-operands"

// NewYodaConditionRule constructs the rule for equality comparisons that put
// a literal constant on the left.
func NewYodaConditionRule() Rule {
	return yodaConditionRule{}
}

func (yodaConditionRule) Metadata() Metadata {
	metadata := styleMetadata(
		"yoda-condition",
		"detects equality comparisons that put a literal constant on the left",
		"A Yoda condition such as if 42 == x puts the constant first. Languages where assignment is an expression use it to turn a mistyped if (x = 42) into a compile error, but Go rejects an assignment in a condition, so the order only makes the comparison harder to read. Write x == 42 instead. Staticcheck reports the same convention as ST1017.",
		RequireTypes,
		[]NodeKind{NodeBinaryExpr},
		[]string{
			"Only == and != are reported. The left operand must be a constant written without identifiers, such as 0, \"\", or 1 << 3, and the right operand must not be one; a named constant on the left, such as math.MaxInt or http.StatusOK, is not reported.",
			"Ordering comparisons such as 0 > y are not reported, as in Staticcheck, because swapping them also needs the operator reversed.",
			"When a reported comparison sits inside the right operand of another, only the inner one offers a fix, because the two swaps would overlap.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Put the variable first",
			Incorrect: "if 0 == count { return }",
			Correct: "if count == 0 { return }",
		},
	)
	metadata.Fixes = []FixMetadata{
		{
			Name: swapYodaOperandsFix,
			Description: "swap the operands so the constant is on the right",
			Safety: FixSafe,
		},
	}
	return metadata
}

func (yodaConditionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	comparison, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"yoda-condition requires a binary expression and type information",
		)
	}
	if !yodaComparison(ctx, comparison) {
		return nil, nil
	}
	whole, err := ctx.Range(comparison)
	if err != nil {
		return nil, err
	}
	left, err := ctx.Range(comparison.X)
	if err != nil {
		return nil, err
	}
	right, err := ctx.Range(comparison.Y)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "yoda-condition",
		Message: "don't use Yoda conditions",
		Range: whole,
		Help: "put the constant on the right of the comparison",
	}
	// A Yoda comparison inside the right operand has its own swap, and the two
	// fixes would overlap, so only the innermost one is offered.
	nested := false
	ast.Inspect(
		comparison.Y,
		func(node ast.Node) bool {
			inner, ok := node.(*ast.BinaryExpr)
			nested = nested || ok && yodaComparison(ctx, inner)
			return !nested
		},
	)
	if nested {
		return []Finding{finding}, nil
	}
	text := ctx.File().Bytes()
	moved := string(text[left.Start:left.End])
	// Comparisons group left to right, so a comparison that may stand
	// unparenthesized on the left needs parentheses on the right.
	if operand, ok := comparison.X.(*ast.BinaryExpr);
		ok && operand.Op.Precedence() <= comparison.Op.Precedence() {
		moved = "(" + moved + ")"
	}
	finding.Fixes = []Fix{
		{
			Name: swapYodaOperandsFix,
			Safety: FixSafe,
			Edits: []Edit{
				{Range: left, NewText: string(text[right.Start:right.End])},
				{Range: right, NewText: moved},
			},
		},
	}
	return []Finding{finding}, nil
}

// yodaComparison reports whether a comparison is == or != with a literal
// constant on the left and anything else on the right.
func yodaComparison(ctx *TypesContext, comparison *ast.BinaryExpr) bool {
	return (comparison.Op == token.EQL || comparison.Op == token.NEQ) &&
		literalConstant(ctx, comparison.X) &&
		!literalConstant(ctx, comparison.Y)
}

// literalConstant reports whether an expression has a constant value and is
// written without any identifier, as Staticcheck's TrulyConstantExpression.
func literalConstant(ctx *TypesContext, expression ast.Expr) bool {
	if ctx.Info().Types[expression].Value == nil {
		return false
	}
	literal := true
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if _, identifier := node.(*ast.Ident); identifier {
				literal = false
			}
			return literal
		},
	)
	return literal
}
