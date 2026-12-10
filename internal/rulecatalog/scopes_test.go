package rulecatalog

import (
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/policy/analyzers/packagelayout"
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

// closureProgramReaders are the package rules with dependency syntax whose
// findings were audited to depend only on packages their package imports,
// though they read the whole load to find them. Other such rules may read
// unrelated packages of the run and so must be run-scoped.
var closureProgramReaders = map[string]string{
	"callee-drops-context": "learns context facts of callees, which are imported",
	"deprecated-identifier-use": "collects deprecations of the objects a package uses",
	"odd-pair-argument": "memoizes facts of called functions on demand",
	"persisted-iota-enum": "maps package IDs to modules for enum types the package uses",
}

// minimumScope is the narrowest scope a rule could have, judged from the
// inputs its kind and metadata give it.
func minimumScope(rule rules.Rule, metadata rules.Metadata) rules.Scope {
	_, syntax := rule.(rules.SyntaxRule)
	_, syntaxFile := rule.(rules.SyntaxFileRule)
	_, packageRule := rule.(rules.PackageRule)
	_, controlFlow := rule.(rules.ControlFlowRule)
	_, ssa := rule.(rules.SSARule)
	_, audited := closureProgramReaders[metadata.ID]
	switch {
	// Only package-layout's directory listings are listed again for a
	// reused result.
	case analysis.AnalyzerRuleReadsDirectories(rule) && metadata.ID != packagelayout.Rule.ID,
		packageRule && metadata.RequiresDependencySyntax && !audited:
		return rules.ScopeRun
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

// TestCatalogDeclaresEverySyntaxRuleFileScoped keeps the syntax result
// cache in use: runs keep syntax findings per file contents only while every
// selected syntax rule is file-scoped, so a wider one would silently make
// every run check every file again.
func TestCatalogDeclaresEverySyntaxRuleFileScoped(t *testing.T) {
	t.Parallel()

	registry, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range registry.IDs() {
		metadata, _ := registry.Metadata(id)
		if metadata.Requirement == rules.RequireSyntax &&
			metadata.Scope != rules.ScopeFile {
			t.Errorf(
				"%s: syntax rule declares scope %q, want %q",
				id,
				metadata.Scope,
				rules.ScopeFile,
			)
		}
	}
}
