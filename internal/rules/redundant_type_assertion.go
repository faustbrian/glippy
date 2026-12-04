package rules

import (
	"fmt"
	"go/ast"
	"go/types"
)

type redundantTypeAssertionRule struct{}

// NewRedundantTypeAssertionRule constructs the rule for type assertions to the
// interface type the operand already has.
func NewRedundantTypeAssertionRule() Rule {
	return redundantTypeAssertionRule{}
}

func (redundantTypeAssertionRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-type-assertion",
		Summary: "detects type assertions to the interface type the value already has",
		Documentation: "Asserting a value to the interface type it already has can only fail when the value is nil. Such an assertion is usually left over from a time when the value had another type. When the intent is a nil check, comparing with nil states it directly instead of relying on the assertion to panic or report false. This is Staticcheck's S1040.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeTypeAssertExpr},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"No fix is offered: a single-value assertion of a nil interface value panics and a comma-ok assertion reports false, so removing the assertion changes behaviour whenever the value can be nil. Staticcheck offers no fix either.",
			"Type switch guards are not reported, as in Staticcheck.",
		},
		Examples: []Example{
			{
				Title: "Use the value or compare it with nil",
				Incorrect: "var reader io.Reader = source\nuse(reader.(io.Reader))",
				Correct: "var reader io.Reader = source\nuse(reader)",
			},
		},
	}
}

func (redundantTypeAssertionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	assertion, ok := node.(*ast.TypeAssertExpr)
	if !ok {
		return nil, fmt.Errorf("redundant-type-assertion requires a type assertion")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-type-assertion requires type information")
	}
	if assertion.Type == nil {
		return nil, nil
	}
	target := ctx.Info().TypeOf(assertion.Type)
	operand := ctx.Info().TypeOf(assertion.X)
	if target == nil || !types.IsInterface(target) || !types.Identical(target, operand) {
		return nil, nil
	}
	range_, err := ctx.Range(assertion)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "redundant-type-assertion",
			Message: "type assertion to the same type: " +
				types.ExprString(assertion.X) +
				" already has type " +
				types.ExprString(assertion.Type),
			Range: range_,
			Help: "use the value directly, or compare it with nil if that is the intent",
		},
	}, nil
}
