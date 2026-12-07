package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

const (
	doubleComparisonID = "double-comparison"
	mergeComparisonsFix = "merge-comparisons"
)

type doubleComparisonRule struct{}

// NewDoubleComparisonRule constructs the rule for two comparisons of the same
// operands that one comparison operator expresses.
func NewDoubleComparisonRule() Rule {
	return doubleComparisonRule{}
}

func (doubleComparisonRule) Metadata() Metadata {
	return Metadata{
		ID: doubleComparisonID,
		Summary: "detects two comparisons of the same operands that one operator expresses, such as a == b || a < b",
		Documentation: "a == b || a < b is a <= b, a == b || a > b is a >= b, a < b || a > b is a != b, and a <= b && a >= b is a == b. Writing two comparisons makes the reader combine them to find the single relation they express. Clippy reports the same shapes as double_comparisons. The two comparisons must compare the same operands, in either order, and each operand must give the same value when evaluated twice. A merged comparison evaluates each operand once instead of twice, which is the same result because the operands are repeatable. a < b || a > b is not reported for floating-point operands, because it is false for NaN where a != b is true; the other three forms give the same result for NaN.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBinaryExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: mergeComparisonsFix,
				Description: "replace the two comparisons with the one comparison they express",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only a || or && whose two direct operands, after parentheses, are the comparisons is reported; a pair inside a longer chain such as x || a == b || a < b is not, because the chain groups x with the first comparison.",
			"Operands are compared by their printed form, so different spellings of the same value are not matched.",
			"Operands that contain a function call other than a type conversion or the len, cap, min, max, real, imag, or complex builtins, or a channel receive, are not reported, because two evaluations can differ.",
			"Redundant pairs such as a == b || a <= b are not reported, as in clippy.",
			"The fix is withheld when the comparisons contain a comment, which it would delete.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Use the single operator",
				Incorrect: "if count == limit || count < limit {",
				Correct: "if count <= limit {",
			},
		},
	}
}

func (doubleComparisonRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	expression, ok := node.(*ast.BinaryExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a binary expression and type information",
			doubleComparisonID,
		)
	}
	merged := mergeComparisons(ctx.Info(), expression)
	if merged == nil {
		return nil, nil
	}
	whole, err := ctx.Range(expression)
	if err != nil {
		return nil, err
	}
	left, err := ctx.Range(merged.left)
	if err != nil {
		return nil, err
	}
	right, err := ctx.Range(merged.right)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: doubleComparisonID,
		Message: "these two comparisons are one " +
			merged.operator.String() +
			" comparison",
		Range: whole,
		Help: "use the single comparison",
	}
	if !rangeContainsComment(ctx.File().Comments(), whole) {
		text := ctx.File().Bytes()
		replacement := string(text[left.Start:left.End]) +
			" " +
			merged.operator.String() +
			" " +
			string(text[right.Start:right.End])
		finding.Fixes = []Fix{
			{
				Name: mergeComparisonsFix,
				Safety: FixSafe,
				Edits: []Edit{{Range: whole, NewText: replacement}},
			},
		}
	}
	return []Finding{finding}, nil
}

type mergedComparison struct {
	left, right ast.Expr
	operator token.Token
}

// mergeComparisons returns the single comparison that a || or && of two
// comparisons of the same operands expresses, or nil.
func mergeComparisons(info *types.Info, expression *ast.BinaryExpr) *mergedComparison {
	if expression.Op != token.LOR && expression.Op != token.LAND {
		return nil
	}
	first, ok := ast.Unparen(expression.X).(*ast.BinaryExpr)
	if !ok || !comparisonOperator(first.Op) {
		return nil
	}
	second, ok := ast.Unparen(expression.Y).(*ast.BinaryExpr)
	if !ok || !comparisonOperator(second.Op) {
		return nil
	}
	if !operandIsRepeatable(info, first.X) || !operandIsRepeatable(info, first.Y) {
		return nil
	}
	firstLeft, firstRight := types.ExprString(first.X), types.ExprString(first.Y)
	secondLeft, secondRight := types.ExprString(second.X), types.ExprString(second.Y)
	secondOperator := second.Op
	switch {
	case firstLeft == secondLeft && firstRight == secondRight:
	case firstLeft == secondRight && firstRight == secondLeft:
		secondOperator = reversedComparison(secondOperator)
	default:
		return nil
	}
	pair := func(a, b token.Token) bool {
		return first.Op == a && secondOperator == b || first.Op == b && secondOperator == a
	}
	// ordering is the comparison of a pair that is not the equality.
	ordering := first
	if first.Op == token.EQL {
		ordering = second
	}
	switch {
	case expression.Op == token.LOR &&
		(pair(token.EQL, token.LSS) || pair(token.EQL, token.GTR)):
		operator := token.LEQ
		if ordering.Op == token.GTR {
			operator = token.GEQ
		}
		return &mergedComparison{left: ordering.X, right: ordering.Y, operator: operator}
	case expression.Op == token.LOR &&
		pair(token.LSS, token.GTR) &&
		!typeMayHoldFloat(info.TypeOf(first.X), map[*types.TypeParam]bool{}):
		return &mergedComparison{left: first.X, right: first.Y, operator: token.NEQ}
	case expression.Op == token.LAND && pair(token.LEQ, token.GEQ):
		return &mergedComparison{left: first.X, right: first.Y, operator: token.EQL}
	}
	return nil
}

// reversedComparison returns the operator that compares the operands in the
// other order: a < b is b > a.
func reversedComparison(operator token.Token) token.Token {
	switch operator {
	case token.LSS:
		return token.GTR
	case token.GTR:
		return token.LSS
	case token.LEQ:
		return token.GEQ
	case token.GEQ:
		return token.LEQ
	}
	return operator
}
