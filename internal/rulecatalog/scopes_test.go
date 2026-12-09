package rulecatalog

import (
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestCatalogDeclaresEveryRuleScopeWithinWhatItReads requires a declared
// scope for every rule, since an undeclared one counts as run-wide, and
// refuses a declaration narrower than what the rule's kind and metadata let
// it read.
func TestCatalogDeclaresEveryRuleScopeWithinWhatItReads(t *testing.T) {
	t.Parallel()

	registry, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range registry.IDs() {
		rule, _ := registry.Lookup(id)
		metadata, _ := registry.Metadata(id)
		if metadata.Scope == "" {
			t.Errorf("%s: no scope declared in scopes.csv", id)
			continue
		}
		if minimum := minimumScope(rule, metadata); !minimum.Within(metadata.Scope) {
			t.Errorf("%s: scope %q is narrower than %q", id, metadata.Scope, minimum)
		}
	}
	scopes, err := ruleScopes()
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != len(registry.IDs()) {
		t.Errorf(
			"scopes.csv declares %d rules, the catalog has %d",
			len(scopes),
			len(registry.IDs()),
		)
	}
}

// minimumScope is the narrowest scope a rule could have, judged from the
// inputs its kind and metadata give it.
func minimumScope(rule rules.Rule, metadata rules.Metadata) rules.Scope {
	_, syntax := rule.(rules.SyntaxRule)
	_, syntaxFile := rule.(rules.SyntaxFileRule)
	_, controlFlow := rule.(rules.ControlFlowRule)
	_, ssa := rule.(rules.SSARule)
	switch {
	case metadata.RequiresDependencySyntax ||
		metadata.RequiresEffectFacts ||
		metadata.RequiresPurityFacts ||
		controlFlow ||
		ssa ||
		analysis.AnalyzerRuleMayReadFacts(rule):
		return rules.ScopeClosure
	case syntax || syntaxFile || metadata.Requirement == rules.RequireSyntax:
		return rules.ScopeFile
	}
	return rules.ScopePackage
}
