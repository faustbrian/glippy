package rules

import (
	"fmt"
	"go/ast"

	"github.com/faustbrian/glippy/internal/source"
)

const duplicateSwitchCaseID = "duplicate-switch-case"

type duplicateSwitchCaseRule struct{}

// NewDuplicateSwitchCaseRule constructs the rule for case expressions that
// repeat an earlier case of the same switch.
func NewDuplicateSwitchCaseRule() Rule {
	return duplicateSwitchCaseRule{}
}

func (duplicateSwitchCaseRule) Metadata() Metadata {
	return Metadata{
		ID: duplicateSwitchCaseID,
		Summary: "detects case expressions repeated in one switch",
		Documentation: "A switch compares its tag with the case expressions in order and runs the first case that matches. When a side-effect-free case expression repeats an earlier one, and no case between them has a call, receive or address operation, the later case can never match, which usually means a copied case was not updated. The compiler rejects repeated integer, float and string constants, but not repeated boolean constants, variables, field selections, index expressions or conditions such as case x > y in a switch without a tag. duplicate-condition reports the same mistake in if/else-if chains, and gocritic reports it as dupCase.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeSwitchStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Case expressions are compared by their printed form after removing outer parentheses, so different spellings of the same value are not reported.",
			"A case expression that contains a call, a channel receive or an address operation is not compared, because two evaluations can differ, and cases after it are not compared with cases before it, because it may change what they read.",
			"Type switches and select statements are not checked; the compiler rejects repeated types in a type switch.",
		},
		Examples: []Example{
			{
				Title: "Repeated case",
				Incorrect: "switch status {\ncase cfg.active:\n\tserve()\ncase cfg.active:\n\tretire()\n}",
				Correct: "switch status {\ncase cfg.active:\n\tserve()\ncase cfg.retired:\n\tretire()\n}",
			},
		},
	}
}

func (duplicateSwitchCaseRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.SwitchStmt)
	if !ok || ctx == nil {
		return nil, fmt.Errorf(
			"%s requires a switch statement and context",
			duplicateSwitchCaseID,
		)
	}
	first := make(map[string]source.Range)
	reported := make(map[string]bool)
	findings := make([]Finding, 0)
	for _, item := range statement.Body.List {
		for _, expression := range item.(*ast.CaseClause).List {
			if !conditionIsSideEffectFree(expression) {
				// Its evaluation may change what a later case reads, so
				// later cases are compared only with each other.
				first = make(map[string]source.Range)
				continue
			}
			fingerprint, err := conditionFingerprint(ast.Unparen(expression))
			if err != nil {
				return nil, err
			}
			at, err := ctx.Range(expression)
			if err != nil {
				return nil, err
			}
			earlier, repeated := first[fingerprint]
			if !repeated {
				first[fingerprint] = at
				continue
			}
			if reported[fingerprint] {
				continue
			}
			reported[fingerprint] = true
			findings = append(
				findings,
				Finding{
					MessageKey: duplicateSwitchCaseID,
					Message: "case expression occurs more than once in this switch",
					Range: at,
					Label: "repeated here",
					Related: []Related{
						{
							Range: earlier,
							Message: "first occurrence of this case",
							Label: "first matched here",
						},
					},
					Help: "change the repeated case expression, since it never matches",
				},
			)
		}
	}
	return findings, nil
}
