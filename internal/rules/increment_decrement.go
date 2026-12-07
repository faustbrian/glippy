package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

type incrementDecrementRule struct{}

const incrementDecrementFix = "use-increment-decrement"

// NewIncrementDecrementRule constructs the rule for x += 1 and x -= 1
// statements that Go spells x++ and x--.
func NewIncrementDecrementRule() Rule {
	return incrementDecrementRule{}
}

func (incrementDecrementRule) Metadata() Metadata {
	return Metadata{
		ID: "increment-decrement",
		Summary: "detects x += 1 and x -= 1 statements that can be written x++ and x--",
		Documentation: "Go has increment and decrement statements, and the Go specification defines x++ as x += 1 and x-- as x -= 1. Code Review Comments and revive's increment-decrement rule ask for the shorter form, which readers recognise at a glance. The rule reports an assignment of the literal 1 with += or -= to a single operand.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: incrementDecrementFix,
				Description: "replace the assignment with an increment or decrement statement",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only the decimal literal 1 is reported, as in revive; 0x1, 1.0 and a constant equal to 1 are not.",
			"The fix is withheld when a comment sits inside the statement.",
		},
		Examples: []Example{
			{Title: "Increment with ++", Incorrect: "count += 1", Correct: "count++"},
		},
	}
}

func (incrementDecrementRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"increment-decrement requires an assignment statement and source file",
		)
	}
	if len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return nil, nil
	}
	literal, _ := assignment.Rhs[0].(*ast.BasicLit)
	if literal == nil || literal.Kind != token.INT || literal.Value != "1" {
		return nil, nil
	}
	operator := "++"
	switch assignment.Tok {
	case token.ADD_ASSIGN:
	case token.SUB_ASSIGN:
		operator = "--"
	default:
		return nil, nil
	}
	statementRange, err := ctx.Range(assignment)
	if err != nil {
		return nil, err
	}
	statement, _ := ctx.File().Slice(statementRange)
	// Positions within one file differ by byte offsets, so the operand is
	// the statement text up to the operand's end.
	operand := statement[:assignment.Lhs[0].End() - assignment.Pos()]
	replacement := operand + operator
	finding := Finding{
		MessageKey: "increment-decrement",
		Message: fmt.Sprintf("should replace %s with %s", statement, replacement),
		Range: statementRange,
		Help: fmt.Sprintf("write %s", replacement),
	}
	if rangeContainsComment(ctx.File().Comments(), statementRange) {
		finding.WithheldFixes = commentWithheldFix(
			incrementDecrementFix,
			"rewriting the statement would remove its comment",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: incrementDecrementFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: statementRange, NewText: replacement}},
		},
	}
	return []Finding{finding}, nil
}
