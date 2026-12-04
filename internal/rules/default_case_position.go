package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

type defaultCasePositionRule struct{}

// NewDefaultCasePositionRule constructs the rule for switch statements whose
// default case sits between other cases.
func NewDefaultCasePositionRule() Rule {
	return defaultCasePositionRule{}
}

func (defaultCasePositionRule) Metadata() Metadata {
	return styleMetadata(
		"default-case-position",
		"detects a switch default case placed between other cases",
		"A reader looks for a switch's default case at the start or the end. A default case in the middle is easy to miss and makes the cases after it look unreachable, although Go tries every case before the default. Staticcheck reports the same convention as ST1015.",
		RequireSyntax,
		[]NodeKind{NodeSwitchStmt},
		[]string{
			"Only expression switches are checked; type switches are not, as in Staticcheck.",
			"A default case that falls through to the next case, or that the previous case falls through to, is not reported, because moving it would change control flow.",
			"No fix is offered because moving the case also moves its comments and may change fallthrough behavior.",
			"Generated files are excluded.",
		},
		Example{
			Title: "Put the default case last",
			Incorrect: "switch x {\ncase 1:\n\tone()\ndefault:\n\tother()\ncase 2:\n\ttwo()\n}",
			Correct: "switch x {\ncase 1:\n\tone()\ncase 2:\n\ttwo()\ndefault:\n\tother()\n}",
		},
	)
}

func (defaultCasePositionRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.SwitchStmt)
	if !ok || ctx == nil {
		return nil, fmt.Errorf("default-case-position requires a switch statement")
	}
	clauses := statement.Body.List
	for index, clause := range clauses {
		defaultClause := clause.(*ast.CaseClause)
		if defaultClause.List != nil {
			continue
		}
		if index == 0 ||
			index == len(clauses) - 1 ||
			caseFallsThrough(clauses[index - 1].(*ast.CaseClause)) ||
			caseFallsThrough(defaultClause) {
			return nil, nil
		}
		range_, err := ctx.PositionRange(defaultClause.Case, defaultClause.Colon + 1)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "default-case-position",
				Message: "default case should be first or last in switch statement",
				Range: range_,
				Help: "move the default case to the start or the end of the switch",
			},
		}, nil
	}
	return nil, nil
}

// caseFallsThrough reports whether a case clause ends in a fallthrough
// statement, which Go allows only as its last non-empty statement.
func caseFallsThrough(clause *ast.CaseClause) bool {
	for index := len(clause.Body) - 1; index >= 0; index-- {
		switch statement := clause.Body[index].(type) {
		case *ast.EmptyStmt:
		case *ast.BranchStmt:
			return statement.Tok == token.FALLTHROUGH
		default:
			return false
		}
	}
	return false
}
