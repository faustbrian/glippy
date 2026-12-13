// Package policyrules registers the organization policy rules (ADR 0023).
// Each ported rule runs its go-analysis v1.4.0 analyzer, unchanged under
// internal/policy/upstream, through the typed go/analysis adapter, and builds
// that analyzer from [lint.policy] exactly as the go-analysis driver builds it
// from its YAML policy. Native rules run their own analyzers under
// internal/policy/analyzers through the same adapter.
package policyrules

import (
	"fmt"
	"slices"

	goanalysis "golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/policy"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// definition is one policy rule, ported from go-analysis or native, and the
// Glippy documentation that its rule metadata does not carry.
type definition struct {
	rule shared.Rule
	// construct builds a fresh analyzer from the policy; for a ported rule it
	// mirrors the go-analysis driver's buildSpecs.
	construct analysis.PolicyAnalyzerFactory
	// policyKeys names the [lint.policy] keys the rule reads.
	policyKeys []string
	// owner is the governance owner of the rule.
	owner string
	// overlaps names neighboring rules and tools and how the work is split.
	overlaps string
	// remediation replaces the ported rule's remediation where Glippy's
	// policy recommends something else.
	remediation string
	documentation string
	example rules.Example
	limitations []string
	// native marks a rule written for Glippy rather than ported from
	// go-analysis.
	native bool
	// moduleFile builds a check of main modules' go.mod files instead of an
	// analyzer; such a rule sets no construct.
	moduleFile analysis.ModuleFileCheckFactory
	// compiledSyntax marks an analyzer that builds its own SSA program from
	// the pass and so needs every compiled file, including cgo output.
	compiledSyntax bool
}

// commonLimitations apply to every policy rule because they are properties of
// the go-analysis driver the rules reproduce.
var commonLimitations = []string{
	"Test files and external test packages are never analyzed, because go-analysis loads packages without tests.",
	"Diagnostics offer no fixes, as in go-analysis.",
}

// nativeLimitations apply to every native policy rule because they are
// properties of the policy adapter.
var nativeLimitations = []string{
	"Test files and external test packages are never analyzed, like every policy rule.",
	"Diagnostics offer no fixes.",
}

// moduleFileLimitations apply to every go.mod policy rule because they are
// properties of the go.mod source.
var moduleFileLimitations = []string{
	"Only the go.mod file of a main module that owns an analyzed package is checked; go.work files are not.",
	"glippy lsp checks every open go.mod file as its module's go.mod, including one " +
		"that glippy check would not reach.",
	"Diagnostics offer no fixes.",
}

// Rules returns every policy rule adapted for the Glippy registry.
func Rules() ([]rules.Rule, error) {
	adapted := make([]rules.Rule, 0, len(definitions))
	for _, current := range definitions {
		rule, err := current.adapt()
		if err != nil {
			return nil, fmt.Errorf("adapt policy rule %q: %w", current.rule.ID, err)
		}
		adapted = append(adapted, rule)
	}
	return adapted, nil
}

// adapt adapts the rule as a go.mod rule or a policy analyzer.
func (d definition) adapt() (rules.Rule, error) {
	if d.moduleFile != nil {
		return analysis.AdaptModuleFileRule(d.moduleFile, d.metadata())
	}
	return analysis.AdaptPolicyAnalyzerFactory(
		d.construct,
		analysis.AnalyzerAdapterOptions{
			Metadata: d.metadata(),
			ReadOnlyAudited: true,
			CompiledSyntax: d.compiledSyntax,
		},
	)
}

func (d definition) metadata() rules.Metadata {
	remediation := d.rule.Remediation
	if d.remediation != "" {
		remediation = d.remediation
	}
	documentation := d.rule.Rationale + " " + remediation + "\n\n" + d.documentation
	if d.overlaps != "" {
		documentation += "\n\n" + d.overlaps
	}
	if len(d.policyKeys) == 0 {
		documentation += "\n\nThe rule has no [lint.policy] configuration."
	} else {
		documentation += "\n\nConfigured by [lint.policy] " + quotedList(d.policyKeys) + "."
	}
	documentation += " Owner: " + d.owner + "."
	return rules.Metadata{
		ID: d.rule.ID,
		Summary: d.rule.Rationale,
		Documentation: documentation,
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetPolicy},
		MinimumGoVersion: "1.25",
		Requirement: rules.RequireTypes,
		NodeInterests: []rules.NodeKind{rules.NodeFile},
		RunOnGenerated: true,
		Categories: []rules.Category{category(d.rule.Category)},
		KnownLimitations: append(slices.Clone(d.limitations), d.commonLimitations()...),
		Examples: []rules.Example{d.example},
	}
}

func (d definition) commonLimitations() []string {
	if d.moduleFile != nil {
		return moduleFileLimitations
	}
	if d.native {
		return nativeLimitations
	}
	return commonLimitations
}

// category maps a go-analysis category onto the nearest Glippy category.
func category(upstream shared.Category) rules.Category {
	switch upstream {
	case shared.CategorySecurity, shared.CategorySafety:
		return rules.CategorySafety
	case shared.CategoryMoney:
		return rules.CategoryCorrectness
	default:
		return rules.CategoryMaintainability
	}
}

func quotedList(values []string) string {
	result := ""
	for index, value := range values {
		switch {
		case index == 0:
		case index == len(values) - 1:
			result += " and "
		default:
			result += ", "
		}
		result += "`" + value + "`"
	}
	return result
}

// fresh returns an independent copy of a stateless upstream package-level
// analyzer, so each run receives its own graph as the adapter requires.
func fresh(upstream *goanalysis.Analyzer) func(policy.Policy) (*goanalysis.Analyzer, error) {
	return func(policy.Policy) (*goanalysis.Analyzer, error) {
		copied := *upstream
		return &copied, nil
	}
}
