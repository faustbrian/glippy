package rules

import (
	"fmt"
	"go/ast"
)

type newMapInsteadOfClearRule struct{}

// NewNewMapInsteadOfClearRule constructs the new-map-instead-of-clear rule.
func NewNewMapInsteadOfClearRule() Rule {
	return newMapInsteadOfClearRule{}
}

func (newMapInsteadOfClearRule) Metadata() Metadata {
	return Metadata{
		ID: "new-map-instead-of-clear",
		Summary: "detects stub",
		Documentation: "Stub documentation.",
		KnownLimitations: []string{"Stub."},
		Examples: []Example{{Title: "Stub", Incorrect: "a", Correct: "b"}},
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryStyle},
	}
}

func (newMapInsteadOfClearRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if _, ok := node.(*ast.AssignStmt); !ok || ctx == nil {
		return nil, fmt.Errorf("new-map-instead-of-clear requires context")
	}
	return nil, nil
}
