package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

type forTrueLoopRule struct{}

const forTrueLoopFix = "remove-true-condition"

// NewForTrueLoopRule constructs the rule for loops written as for true {}.
func NewForTrueLoopRule() Rule {
	return forTrueLoopRule{}
}

func (forTrueLoopRule) Metadata() Metadata {
	return Metadata{
		ID: "for-true-loop",
		Summary: "detects for loops whose only clause is the constant true",
		Documentation: "A for statement without a condition already loops forever, so for true { ... } spells the same loop with a condition that never changes. Writing for { ... } is the idiomatic form and tells the reader at once that only a break, return, or panic ends the loop. This is Staticcheck's S1006.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: forTrueLoopFix,
				Description: "remove the true condition",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"The condition must be an identifier that names a true boolean constant of type bool or untyped bool, as in Staticcheck; a parenthesized condition, a constant of a named or alias boolean type, and a loop with an init or post statement are not reported.",
			"The fix is offered only for the predeclared true; a package constant may be false under other build tags, so removing it is left to the author.",
			"A diagnostic has no automatic fix when removing the condition would remove a comment.",
		},
		Examples: []Example{
			{
				Title: "Loop without a condition",
				Incorrect: "for true {\n\tserve()\n}",
				Correct: "for {\n\tserve()\n}",
			},
		},
	}
}

func (forTrueLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	loop, ok := node.(*ast.ForStmt)
	if !ok {
		return nil, fmt.Errorf("for-true-loop requires a for statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("for-true-loop requires type information")
	}
	if loop.Init != nil || loop.Post != nil {
		return nil, nil
	}
	condition, _ := loop.Cond.(*ast.Ident)
	if condition == nil {
		return nil, nil
	}
	value, _ := ctx.Info().ObjectOf(condition).(*types.Const)
	if value == nil || !trueBooleanConstant(value) {
		return nil, nil
	}
	header, err := ctx.PositionRange(loop.For, loop.Body.Lbrace)
	if err != nil {
		return nil, err
	}
	keywordEnd := header.Start + len(token.FOR.String())
	finding := Finding{
		MessageKey: "for-true-loop",
		Message: "for " + condition.Name + " loops forever; the condition is redundant",
		Range: source.Range{
			Start: header.Start,
			End: header.Start + int(condition.End() - loop.For),
		},
		Help: "write for { ... } without the condition",
	}
	if value != types.Universe.Lookup("true") {
		return []Finding{finding}, nil
	}
	removed := source.Range{Start: keywordEnd, End: header.End}
	if rangeContainsComment(ctx.File().Comments(), removed) {
		finding.WithheldFixes = commentWithheldFix(
			forTrueLoopFix,
			"removing the condition would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: forTrueLoopFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: removed, NewText: " "}},
		},
	}
	return []Finding{finding}, nil
}

// trueBooleanConstant reports whether a constant is true and has type bool or
// untyped bool, not a named or alias boolean type.
func trueBooleanConstant(value *types.Const) bool {
	basic, _ := value.Type().(*types.Basic)
	if basic == nil || basic.Kind() != types.Bool && basic.Kind() != types.UntypedBool {
		return false
	}
	return constant.BoolVal(value.Val())
}
