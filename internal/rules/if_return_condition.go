package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

type ifReturnConditionRule struct{}

const ifReturnConditionFix = "return-condition"

// NewIfReturnConditionRule constructs the rule for if statements that return
// true or false for their condition at the end of a block.
func NewIfReturnConditionRule() Rule {
	return ifReturnConditionRule{}
}

func (ifReturnConditionRule) Metadata() Metadata {
	return Metadata{
		ID: "if-return-condition",
		Summary: "detects if c { return true }; return false at the end of a block",
		Documentation: "An if statement that returns true when its condition holds, followed by a return of false, returns the condition itself, and the reverse returns its negation. Returning the condition directly states the result once and removes a branch. This is Staticcheck's S1008.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: ifReturnConditionFix,
				Description: "replace the if statement and the return after it with a return of the condition",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"As in Staticcheck, only the last two statements of a block are checked, either of which may be labeled, the if statement has no initializer and no else, both returns have one result that is the predeclared true or false, possibly parenthesized, and the results differ.",
			"As in Staticcheck, a condition that is an && or || expression, possibly parenthesized, is not reported, and an if statement that directly follows another if statement is not reported.",
			"A comment inside the two statements, on the lines between the statement before them and the if statement, or between the final return and the closing brace suppresses the report. This approximates Staticcheck's comment map by position, so it can differ from Staticcheck for unusual comment placements.",
			"Results that are not literals and multiple results are covered by if-as-logical-operator in the pedantic preset; the literal form with an else branch is reported by neither rule, as in Staticcheck.",
			"No fix is offered when either statement is labeled, because removing the label could break a goto or labeled statement that refers to it.",
			"The fix is offered only when the condition is an untyped boolean or has exactly the type of the result, so the return compiles and keeps its dynamic type.",
			"A negated comparison flips its operator, and len, cap, or copy compared with > 0 becomes == 0; ordered comparisons flip only for integer and string operands, so a comparison that may involve NaN is negated with ! instead.",
		},
		Examples: []Example{
			{
				Title: "Return the condition",
				Incorrect: "if len(name) > 0 {\n\treturn true\n}\nreturn false",
				Correct: "return len(name) > 0",
			},
			{
				Title: "Return the negated condition",
				Incorrect: "if a != b {\n\treturn false\n}\nreturn true",
				Correct: "return a == b",
			},
		},
	}
}

func (ifReturnConditionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	block, ok := node.(*ast.BlockStmt)
	if !ok {
		return nil, fmt.Errorf("if-return-condition requires a block statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("if-return-condition requires type information")
	}
	info := ctx.Info()
	shape, found := ifReturnConditionShape(info, block)
	if !found {
		return nil, nil
	}
	region, err := ctx.PositionRange(shape.after, block.Rbrace)
	if err != nil {
		return nil, err
	}
	// PositionRange has validated the region against the physical source.
	text, _ := ctx.File().Slice(region)
	statementStart := region.Start + int(shape.statement.Pos() - shape.after)
	if commentBeforeClosingBrace(ctx.File().Comments(), region, statementStart, text) {
		return nil, nil
	}
	offset := func(position token.Pos) int {
		return int(position - shape.after)
	}
	snippet := func(expression ast.Expr) string {
		return text[offset(expression.Pos()):offset(expression.End())]
	}
	condition := shape.statement.Cond
	rendered := snippet(condition)
	if shape.negate {
		rendered = negatedConditionSource(info, condition, snippet)
	}
	finding := Finding{
		MessageKey: "if-return-condition",
		Message: fmt.Sprintf(
			"if statement returns %t when its condition holds and %t otherwise",
			!shape.negate,
			shape.negate,
		),
		Range: source.Range{
			Start: region.Start + offset(shape.statement.Pos()),
			End: region.Start + offset(shape.statement.End()),
		},
		Help: "return " + rendered,
	}
	slot := info.TypeOf(shape.final.Results[0])
	if !fitsBooleanSlot(info, condition, slot) {
		finding.Help += ", converted to " +
			types.TypeString(slot, types.RelativeTo(ctx.Package()))
		return []Finding{finding}, nil
	}
	if shape.labeled {
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: ifReturnConditionFix,
			Safety: FixSafe,
			Edits: []Edit{
				{
					Range: source.Range{
						Start: finding.Range.Start,
						End: region.Start + offset(shape.final.End()),
					},
					NewText: "return " + rendered,
				},
			},
		},
	}
	return []Finding{finding}, nil
}

// ifReturnCondition is an if statement that returns one boolean literal and
// the return after it that returns the other, at the end of a block.
type ifReturnCondition struct {
	// after is the end of the statement before the if statement, or the
	// position just after the opening brace.
	after token.Pos
	statement *ast.IfStmt
	final *ast.ReturnStmt
	negate bool
	// labeled reports whether either statement carries a label, which the
	// fix would remove.
	labeled bool
}

func ifReturnConditionShape(info *types.Info, block *ast.BlockStmt) (ifReturnCondition, bool) {
	count := len(block.List)
	if count < 2 {
		return ifReturnCondition{}, false
	}
	after := block.Lbrace + 1
	if count >= 3 {
		previous := block.List[count - 3]
		if _, series := previous.(*ast.IfStmt); series {
			return ifReturnCondition{}, false
		}
		after = previous.End()
	}
	statementNode, labeledStatement := unlabeledStatement(block.List[count - 2])
	finalNode, labeledFinal := unlabeledStatement(block.List[count - 1])
	statement, _ := statementNode.(*ast.IfStmt)
	final, _ := finalNode.(*ast.ReturnStmt)
	if statement == nil ||
		final == nil ||
		statement.Init != nil ||
		statement.Else != nil ||
		len(statement.Body.List) != 1 ||
		len(final.Results) != 1 {
		return ifReturnCondition{}, false
	}
	taken, _ := statement.Body.List[0].(*ast.ReturnStmt)
	if taken == nil || len(taken.Results) != 1 {
		return ifReturnCondition{}, false
	}
	first := universeBoolean(info, taken.Results[0])
	second := universeBoolean(info, final.Results[0])
	if first == "" || second == "" || first == second {
		return ifReturnCondition{}, false
	}
	if binary, isBinary := ast.Unparen(statement.Cond).(*ast.BinaryExpr);
		isBinary && !comparisonOperator(binary.Op) {
		return ifReturnCondition{}, false
	}
	return ifReturnCondition{
		after: after,
		statement: statement,
		final: final,
		negate: first == "false",
		labeled: labeledStatement || labeledFinal,
	}, true
}

// unlabeledStatement returns the statement inside any labels and whether it
// had one.
func unlabeledStatement(statement ast.Stmt) (ast.Stmt, bool) {
	labeled := false
	for {
		label, isLabel := statement.(*ast.LabeledStmt)
		if !isLabel {
			return statement, labeled
		}
		statement, labeled = label.Stmt, true
	}
}

func comparisonOperator(operator token.Token) bool {
	switch operator {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	default:
		return false
	}
}

// commentBeforeClosingBrace reports whether a comment starts inside the region
// at or after the if statement, or before it on a line after the region's
// first line. A comment before the if statement on the first line trails the
// statement before it or the opening brace.
func commentBeforeClosingBrace(
	comments []source.Comment,
	region source.Range,
	statementStart int,
	text string,
) bool {
	for _, comment := range comments {
		if comment.Range.Start < region.Start || comment.Range.Start >= region.End {
			continue
		}
		if comment.Range.Start >= statementStart ||
			strings.Contains(text[:comment.Range.Start - region.Start], "\n") {
			return true
		}
	}
	return false
}

// negatedConditionSource renders the negation of a condition. A comparison
// flips its operator when that keeps the result for every operand, a
// negation is removed, and any other binary expression is parenthesized.
func negatedConditionSource(
	info *types.Info,
	condition ast.Expr,
	snippet func(ast.Expr) string,
) string {
	switch value := condition.(type) {
	case *ast.BinaryExpr:
		if operator, flips := negatedComparison(info, value); flips {
			return snippet(value.X) + " " + operator.String() + " " + snippet(value.Y)
		}
		return "!(" + snippet(condition) + ")"
	case *ast.UnaryExpr:
		if value.Op == token.NOT {
			return snippet(value.X)
		}
	}
	return "!" + snippet(condition)
}

// negatedComparison returns the operator whose comparison is the negation of
// the given one. Ordered comparisons flip only for integer and string
// operands, because a comparison with a floating-point NaN is false either
// way round.
func negatedComparison(info *types.Info, comparison *ast.BinaryExpr) (token.Token, bool) {
	switch comparison.Op {
	case token.EQL:
		return token.NEQ, true
	case token.NEQ:
		return token.EQL, true
	}
	if !totallyOrdered(info, comparison.X) || !totallyOrdered(info, comparison.Y) {
		return token.ILLEGAL, false
	}
	switch comparison.Op {
	case token.LSS:
		return token.GEQ, true
	case token.LEQ:
		return token.GTR, true
	case token.GEQ:
		return token.LSS, true
	default:
		// A length is never negative, so len(x) > 0 negates to len(x) == 0.
		if nonNegativeBuiltinCall(info, comparison.X) &&
			zeroIntegerLiteral(info, comparison.Y) {
			return token.EQL, true
		}
		return token.LEQ, true
	}
}

func totallyOrdered(info *types.Info, expression ast.Expr) bool {
	basic, _ := info.TypeOf(expression).Underlying().(*types.Basic)
	return basic != nil && basic.Info() & (types.IsInteger | types.IsString) != 0
}

func nonNegativeBuiltinCall(info *types.Info, expression ast.Expr) bool {
	call, _ := expression.(*ast.CallExpr)
	if call == nil {
		return false
	}
	function, _ := call.Fun.(*ast.Ident)
	if function == nil {
		return false
	}
	builtin, _ := info.Uses[function].(*types.Builtin)
	if builtin == nil {
		return false
	}
	switch builtin.Name() {
	case "len", "cap", "copy":
		return true
	default:
		return false
	}
}

func zeroIntegerLiteral(info *types.Info, expression ast.Expr) bool {
	literal, _ := expression.(*ast.BasicLit)
	return literal != nil &&
		literal.Kind == token.INT &&
		constant.Sign(info.Types[literal].Value) == 0
}
