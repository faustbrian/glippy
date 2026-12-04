package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

type ifAsLogicalOperatorRule struct{}

// NewIfAsLogicalOperatorRule constructs the rule for if statements that return
// a boolean the condition already expresses.
func NewIfAsLogicalOperatorRule() Rule {
	return ifAsLogicalOperatorRule{}
}

func (ifAsLogicalOperatorRule) Metadata() Metadata {
	return Metadata{
		ID: "if-as-logical-operator",
		Summary: "detects if statements that return a boolean the condition already expresses",
		Documentation: "An if statement that returns another boolean when its condition holds and false otherwise is a logical and, and one that returns true or false next to otherwise identical results only restates its condition. Returning the expression directly states the logic once and removes a branch.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeBlockStmt, NodeCaseClause, NodeCommClause},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		KnownLimitations: []string{
			"The if statement must have no initializer, a body that is a single return, and either an else block that is a single return or a return immediately after it.",
			"A single-result form reports only when the branch returns a non-literal boolean and the other path returns false; returning true and false alone is left to if-return-condition, which ports Staticcheck S1008.",
			"A multi-result form reports only when the first results are the literals true and false and every other result is the same identifier, package-qualified identifier, or basic literal on both paths; when the condition calls a function or receives from a channel, only constants, nil, and basic literals qualify, because Go leaves their order against the call unspecified.",
			"The condition and a single result must be untyped booleans or have exactly the type of the result slot, so the suggested expression compiles and keeps its dynamic type.",
			"The help text joins a condition that spans lines into one line and leaves out comments inside it; a multi-line raw string literal inside the condition is joined the same way.",
			"No fix is offered because rewriting long conditions into one expression is a readability decision.",
		},
		Examples: []Example{
			{
				Title: "Return the logical and",
				Incorrect: "if ready { return valid(input) }\nreturn false",
				Correct: "return ready && valid(input)",
			},
			{
				Title: "Return the condition with the other results",
				Incorrect: "if found { return true, nil }\nreturn false, nil",
				Correct: "return found, nil",
			},
		},
	}
}

func (ifAsLogicalOperatorRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("if-as-logical-operator requires type information")
	}
	var statements []ast.Stmt
	switch block := node.(type) {
	case *ast.BlockStmt:
		statements = block.List
	case *ast.CaseClause:
		statements = block.Body
	case *ast.CommClause:
		statements = block.Body
	default:
		return nil, fmt.Errorf(
			"if-as-logical-operator requires a block, case clause, or communication clause",
		)
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for index, statement := range statements {
		ifStatement, _ := statement.(*ast.IfStmt)
		if ifStatement == nil {
			continue
		}
		var following ast.Stmt
		if index + 1 < len(statements) {
			following = statements[index + 1]
		}
		shape, found := logicalReturnShape(info, ifStatement, following)
		if !found {
			continue
		}
		replacement, err := renderLogicalReturn(ctx, shape)
		if err != nil {
			return nil, err
		}
		range_, err := ctx.Range(ifStatement.Cond)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: shape.messageKey,
				Message: "if statement restates a boolean expression",
				Range: range_,
				Help: "return " + replacement + " directly",
			},
		)
	}
	return findings, nil
}

// logicalReturn is the single return that replaces an if statement and its
// alternative return. A logical-and shape uses result; a boolean-result shape
// uses negate and rest.
type logicalReturn struct {
	messageKey string
	condition ast.Expr
	result ast.Expr
	negate bool
	rest []ast.Expr
}

func logicalReturnShape(
	info *types.Info,
	statement *ast.IfStmt,
	following ast.Stmt,
) (logicalReturn, bool) {
	if statement.Init != nil ||
		len(statement.Body.List) != 1 ||
		!isBooleanExpression(info, statement.Cond) {
		return logicalReturn{}, false
	}
	taken, _ := statement.Body.List[0].(*ast.ReturnStmt)
	alternative := alternativeReturn(statement, following)
	if taken == nil ||
		alternative == nil ||
		len(taken.Results) == 0 ||
		len(taken.Results) != len(alternative.Results) {
		return logicalReturn{}, false
	}
	if len(taken.Results) == 1 {
		result := taken.Results[0]
		slot := info.TypeOf(alternative.Results[0])
		if universeBoolean(info, result) != "" ||
			universeBoolean(info, alternative.Results[0]) != "false" ||
			!isBooleanExpression(info, result) ||
			!fitsBooleanSlot(info, statement.Cond, slot) ||
			!fitsBooleanSlot(info, result, slot) {
			return logicalReturn{}, false
		}
		return logicalReturn{
			messageKey: "logical-and",
			condition: statement.Cond,
			result: result,
		}, true
	}
	first := universeBoolean(info, taken.Results[0])
	second := universeBoolean(info, alternative.Results[0])
	if first == "" ||
		second == "" ||
		first == second ||
		!fitsBooleanSlot(info, statement.Cond, info.TypeOf(taken.Results[0])) {
		return logicalReturn{}, false
	}
	ordered := containsCallOrReceive(statement.Cond)
	rest := make([]ast.Expr, 0, len(taken.Results) - 1)
	for position := 1; position < len(taken.Results); position++ {
		left := taken.Results[position]
		right := alternative.Results[position]
		if !isPlainOperand(info, left) ||
			types.ExprString(left) != types.ExprString(right) ||
			info.Uses[rootIdentifier(left)] != info.Uses[rootIdentifier(right)] ||
			ordered && !isOrderIndependentOperand(info, left) {
			return logicalReturn{}, false
		}
		rest = append(rest, left)
	}
	return logicalReturn{
		messageKey: "boolean-result",
		condition: statement.Cond,
		negate: first == "false",
		rest: rest,
	}, true
}

func renderLogicalReturn(ctx *TypesContext, shape logicalReturn) (string, error) {
	condition, err := expressionSource(ctx, shape.condition)
	if err != nil {
		return "", err
	}
	if shape.messageKey == "logical-and" {
		result, err := expressionSource(ctx, shape.result)
		if err != nil {
			return "", err
		}
		return andOperand(shape.condition, condition) +
			" && " +
			andOperand(shape.result, result), nil
	}
	if shape.negate {
		negation, err := negatedSource(ctx, shape.condition)
		if err != nil {
			return "", err
		}
		condition = negation
	}
	parts := []string{condition}
	for _, value := range shape.rest {
		text, err := expressionSource(ctx, value)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, ", "), nil
}

// expressionSource returns an expression's source text with line breaks and
// their indentation joined into single spaces.
func expressionSource(ctx *TypesContext, expression ast.Expr) (string, error) {
	range_, err := ctx.Range(expression)
	if err != nil {
		return "", err
	}
	text, ok := ctx.File().Slice(range_)
	if !ok {
		return "", fmt.Errorf("if-as-logical-operator could not read expression source")
	}
	// Remove comments inside the expression, from the end so earlier offsets
	// stay valid, before joining its lines.
	comments := commentRangesWithin(ctx, range_)
	for index := len(comments) - 1; index >= 0; index-- {
		comment := comments[index]
		text = text[:comment.Start - range_.Start] + text[comment.End - range_.Start:]
	}
	lines := strings.Split(text, "\n")
	parts := make([]string, 0, len(lines))
	for index, line := range lines {
		line = strings.TrimRight(line, " \t\r")
		if index > 0 {
			line = strings.TrimLeft(line, " \t")
		}
		if line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, " "), nil
}

// commentRangesWithin returns the source ranges of comments inside the given
// range, in source order.
func commentRangesWithin(ctx *TypesContext, outer source.Range) []source.Range {
	var ranges []source.Range
	for _, group := range ctx.Syntax().Comments {
		for _, comment := range group.List {
			range_, err := ctx.Range(comment)
			if err != nil || range_.Start < outer.Start || range_.End > outer.End {
				continue
			}
			ranges = append(ranges, range_)
		}
	}
	return ranges
}

// andOperand parenthesizes an unparenthesized or, which binds looser than the
// surrounding and.
func andOperand(expression ast.Expr, text string) string {
	if binary, ok := expression.(*ast.BinaryExpr); ok && binary.Op == token.LOR {
		return "(" + text + ")"
	}
	return text
}

// negatedSource renders the logical negation of an expression. A negation is
// removed instead of doubled, and an unparenthesized binary expression is
// parenthesized.
func negatedSource(ctx *TypesContext, expression ast.Expr) (string, error) {
	if unary, ok := ast.Unparen(expression).(*ast.UnaryExpr); ok && unary.Op == token.NOT {
		return expressionSource(ctx, unary.X)
	}
	text, err := expressionSource(ctx, expression)
	if err != nil {
		return "", err
	}
	if _, ok := expression.(*ast.BinaryExpr); ok {
		return "!(" + text + ")", nil
	}
	return "!" + text, nil
}

// fitsBooleanSlot reports whether a boolean expression can stand in a result
// slot of the given type without a conversion that changes its type.
func fitsBooleanSlot(info *types.Info, expression ast.Expr, slot types.Type) bool {
	type_ := info.TypeOf(expression)
	if basic, ok := type_.(*types.Basic); ok && basic.Kind() == types.UntypedBool {
		return true
	}
	return types.Identical(type_, slot)
}

func containsCallOrReceive(expression ast.Expr) bool {
	found := false
	ast.Inspect(
		expression,
		func(current ast.Node) bool {
			switch value := current.(type) {
			case *ast.CallExpr:
				found = true
			case *ast.UnaryExpr:
				if value.Op == token.ARROW {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// isOrderIndependentOperand reports whether reading the expression gives the
// same value before or after any call: a constant, nil, or a basic literal.
func isOrderIndependentOperand(info *types.Info, expression ast.Expr) bool {
	if _, ok := ast.Unparen(expression).(*ast.BasicLit); ok {
		return true
	}
	switch info.Uses[rootIdentifier(expression)].(type) {
	case *types.Const, *types.Nil:
		return true
	default:
		return false
	}
}

// alternativeReturn returns the return statement that runs when the condition
// is false: the sole statement of an else block, or the statement immediately
// after an if statement without an else.
func alternativeReturn(statement *ast.IfStmt, following ast.Stmt) *ast.ReturnStmt {
	if statement.Else != nil {
		block, _ := statement.Else.(*ast.BlockStmt)
		if block == nil || len(block.List) != 1 {
			return nil
		}
		result, _ := block.List[0].(*ast.ReturnStmt)
		return result
	}
	result, _ := following.(*ast.ReturnStmt)
	return result
}

func isBooleanExpression(info *types.Info, expression ast.Expr) bool {
	basic, _ := info.TypeOf(expression).Underlying().(*types.Basic)
	return basic != nil && basic.Info() & types.IsBoolean != 0
}

// universeBoolean returns "true" or "false" for the predeclared constants and
// an empty string for anything else, including shadowed names.
func universeBoolean(info *types.Info, expression ast.Expr) string {
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if identifier == nil {
		return ""
	}
	switch info.Uses[identifier] {
	case types.Universe.Lookup("true"):
		return "true"
	case types.Universe.Lookup("false"):
		return "false"
	default:
		return ""
	}
}

// isPlainOperand reports whether evaluating the expression twice is the same
// as evaluating it once: an identifier, a package-qualified identifier, or a
// basic literal.
func isPlainOperand(info *types.Info, expression ast.Expr) bool {
	switch value := ast.Unparen(expression).(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return info.Uses[value] != nil
	case *ast.SelectorExpr:
		qualifier, _ := value.X.(*ast.Ident)
		if qualifier == nil {
			return false
		}
		_, isPackage := info.Uses[qualifier].(*types.PkgName)
		return isPackage
	default:
		return false
	}
}

func rootIdentifier(expression ast.Expr) *ast.Ident {
	switch value := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return value
	case *ast.SelectorExpr:
		return value.Sel
	default:
		return nil
	}
}
