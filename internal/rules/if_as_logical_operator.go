package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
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
			"A single-result form reports only when the branch returns a non-literal boolean and the other path returns false; returning true and false alone is left to Staticcheck S1008.",
			"A multi-result form reports only when the first results are the literals true and false and every other result is the same identifier, constant, or literal on both paths.",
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
		messageKey, replacement, found := logicalReturnReplacement(
			info,
			ifStatement,
			following,
		)
		if !found {
			continue
		}
		range_, err := ctx.Range(ifStatement.Cond)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: messageKey,
				Message: "if statement restates a boolean expression",
				Range: range_,
				Help: "return " + replacement + " directly",
			},
		)
	}
	return findings, nil
}

// logicalReturnReplacement reports the return expression that replaces an if
// statement and its alternative return.
func logicalReturnReplacement(
	info *types.Info,
	statement *ast.IfStmt,
	following ast.Stmt,
) (string, string, bool) {
	if statement.Init != nil ||
		len(statement.Body.List) != 1 ||
		!isBooleanExpression(info, statement.Cond) {
		return "", "", false
	}
	taken, _ := statement.Body.List[0].(*ast.ReturnStmt)
	alternative := alternativeReturn(statement, following)
	if taken == nil ||
		alternative == nil ||
		len(taken.Results) == 0 ||
		len(taken.Results) != len(alternative.Results) {
		return "", "", false
	}
	condition := types.ExprString(statement.Cond)
	if len(taken.Results) == 1 {
		result := taken.Results[0]
		if universeBoolean(info, result) != "" ||
			universeBoolean(info, alternative.Results[0]) != "false" ||
			!isBooleanExpression(info, result) {
			return "", "", false
		}
		return "logical-and", operand(statement.Cond) + " && " + operand(result), true
	}
	first := universeBoolean(info, taken.Results[0])
	second := universeBoolean(info, alternative.Results[0])
	if first == "" || second == "" || first == second {
		return "", "", false
	}
	rest := make([]string, 0, len(taken.Results) - 1)
	for position := 1; position < len(taken.Results); position++ {
		left := taken.Results[position]
		right := alternative.Results[position]
		if !isPlainOperand(info, left) ||
			types.ExprString(left) != types.ExprString(right) ||
			info.Uses[rootIdentifier(left)] != info.Uses[rootIdentifier(right)] {
			return "", "", false
		}
		rest = append(rest, types.ExprString(left))
	}
	if first == "false" {
		condition = negated(statement.Cond)
	}
	return "boolean-result", condition + ", " + strings.Join(rest, ", "), true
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

// operand renders an expression for a logical operator, adding parentheses
// when an or would otherwise bind looser than the surrounding and.
func operand(expression ast.Expr) string {
	text := types.ExprString(expression)
	if binary, ok := ast.Unparen(expression).(*ast.BinaryExpr);
		ok && binary.Op.String() == "||" {
		return "(" + text + ")"
	}
	return text
}

// negated renders the logical negation of an expression. A negation is
// removed instead of doubled, and a binary expression is parenthesized.
func negated(expression ast.Expr) string {
	switch value := ast.Unparen(expression).(type) {
	case *ast.UnaryExpr:
		if value.Op == token.NOT {
			return types.ExprString(value.X)
		}
	case *ast.BinaryExpr:
		return "!(" + types.ExprString(value) + ")"
	}
	return "!" + types.ExprString(expression)
}
