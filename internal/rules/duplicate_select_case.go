package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"

	"github.com/faustbrian/glippy/internal/source"
)

const duplicateSelectCaseID = "duplicate-select-case"

type duplicateSelectCaseRule struct{}

// NewDuplicateSelectCaseRule constructs the rule for select cases that wait
// on the same communication as an earlier case with a different body.
func NewDuplicateSelectCaseRule() Rule {
	return duplicateSelectCaseRule{}
}

func (duplicateSelectCaseRule) Metadata() Metadata {
	return Metadata{
		ID: duplicateSelectCaseID,
		Summary: "detects select cases that repeat an earlier case's communication with a different body",
		Documentation: "A select statement runs one case whose communication can proceed, choosing at random when several can. Two cases written the same, such as case <-done: twice, are ready at the same moments, so when the channel is ready Go picks one of their bodies at random. When the bodies differ, that is almost always a case copied and not updated to wait on another channel, and the program behaves differently from run to run. gocritic reports repeated select cases as part of dupCase.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeSelectStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Cases are compared by the printed form of their whole communication, including the variables a receive assigns, so a repeat that binds differently named variables is not reported.",
			"A repeat whose body is printed the same as the earlier case's is not reported, since repeating a case is a known way to make select favour a channel.",
			"A communication whose channel or sent value contains a call, a channel receive or an address operation is not compared, since its two evaluations can differ; this includes <-ctx.Done(), although Done returns the same channel each time.",
			"Each repeated communication is reported once, at its first repetition with a different body.",
		},
		Examples: []Example{
			{
				Title: "Wait on the intended channel",
				Incorrect: "select {\ncase <-done:\n\treturn\ncase <-done:\n\tflush()\n}",
				Correct: "select {\ncase <-done:\n\treturn\ncase <-tick:\n\tflush()\n}",
			},
		},
	}
}

func (duplicateSelectCaseRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.SelectStmt)
	if !ok || ctx == nil {
		return nil, fmt.Errorf(
			"%s requires a select statement and context",
			duplicateSelectCaseID,
		)
	}
	type earlierCase struct {
		at source.Range
		body string
	}
	first := make(map[string]earlierCase)
	reported := make(map[string]bool)
	findings := make([]Finding, 0)
	for _, item := range statement.Body.List {
		clause := item.(*ast.CommClause)
		if clause.Comm == nil || !communicationIsSideEffectFree(clause.Comm) {
			continue
		}
		fingerprint, err := statementsFingerprint([]ast.Stmt{clause.Comm})
		if err != nil {
			return nil, err
		}
		body, err := statementsFingerprint(clause.Body)
		if err != nil {
			return nil, err
		}
		at, err := ctx.Range(clause.Comm)
		if err != nil {
			return nil, err
		}
		earlier, repeated := first[fingerprint]
		if !repeated {
			first[fingerprint] = earlierCase{at: at, body: body}
			continue
		}
		if earlier.body == body || reported[fingerprint] {
			continue
		}
		reported[fingerprint] = true
		findings = append(
			findings,
			Finding{
				MessageKey: duplicateSelectCaseID,
				Message: "this case waits on the same communication as an earlier case of this select, so which of the two bodies runs is chosen at random",
				Range: at,
				Label: "repeated here",
				Related: []Related{
					{
						Range: earlier.at,
						Message: "the earlier case with this communication",
						Label: "first waited on here",
					},
				},
				Help: "wait on the communication this case was meant for, or merge the two cases",
			},
		)
	}
	return findings, nil
}

// communicationIsSideEffectFree reports whether a select case is a send or
// a receive whose channel and sent value can be evaluated twice with the
// same result. The parser also accepts other expressions in a case, which
// only the type checker rejects; those are not compared.
func communicationIsSideEffectFree(communication ast.Stmt) bool {
	var operands []ast.Expr
	switch value := communication.(type) {
	case *ast.SendStmt:
		operands = []ast.Expr{value.Chan, value.Value}
	case *ast.ExprStmt:
		operands = receiveChannel(value.X)
	case *ast.AssignStmt:
		if len(value.Rhs) == 1 {
			operands = receiveChannel(value.Rhs[0])
		}
	}
	if len(operands) == 0 {
		return false
	}
	for _, operand := range operands {
		if !conditionIsSideEffectFree(operand) {
			return false
		}
	}
	return true
}

// receiveChannel returns the channel operand of a receive expression, or
// nothing for any other expression.
func receiveChannel(expression ast.Expr) []ast.Expr {
	receive, ok := ast.Unparen(expression).(*ast.UnaryExpr)
	if !ok || receive.Op != token.ARROW {
		return nil
	}
	return []ast.Expr{receive.X}
}

// statementsFingerprint returns the printed form of statements, such as a
// case's communication or body.
func statementsFingerprint(statements []ast.Stmt) (string, error) {
	var output bytes.Buffer
	for _, statement := range statements {
		if err := format.Node(&output, token.NewFileSet(), statement); err != nil {
			return "", fmt.Errorf("render case body fingerprint: %w", err)
		}
		output.WriteByte('\n')
	}
	return output.String(), nil
}
