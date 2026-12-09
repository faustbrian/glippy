package rules

import (
	"strings"
	"testing"
)

func TestRegistryWithScopesSetsAndValidatesScopes(t *testing.T) {
	t.Parallel()

	registry, err := NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if metadata, _ := registry.Metadata("context-key"); metadata.EffectiveScope() != ScopeRun {
		t.Fatalf("undeclared scope = %q, want run", metadata.EffectiveScope())
	}
	scoped, err := registry.WithScopes(map[string]Scope{"context-key": ScopePackage})
	if err != nil {
		t.Fatal(err)
	}
	if metadata, _ := scoped.Metadata("context-key");
		metadata.EffectiveScope() != ScopePackage {
		t.Fatalf("declared scope = %q, want package", metadata.EffectiveScope())
	}
	if metadata, _ := registry.Metadata("context-key"); metadata.Scope != "" {
		t.Fatalf("WithScopes changed the original registry: %q", metadata.Scope)
	}
	for name, scopes := range
		map[string]map[string]Scope{
			"unknown rule": {"missing": ScopeFile},
			"unknown scope": {"context-key": "module"},
		} {
		if _, err := registry.WithScopes(scopes); err == nil {
			t.Errorf("%s: WithScopes() succeeded", name)
		}
	}
	if _, err := scoped.WithScopes(map[string]Scope{"context-key": ScopeFile}); err == nil {
		t.Error("WithScopes() replaced a declared scope")
	}
	if !ScopeFile.Within(ScopeClosure) ||
		ScopeRun.Within(ScopeClosure) ||
		Scope("x").Within(ScopeRun) {
		t.Error("Within() orders scopes wrongly")
	}
}

func TestRegistryRefusesAnInvalidDeclaredScope(t *testing.T) {
	t.Parallel()

	rule := scopedRule{contextKeyRule{}}
	if _, err := NewRegistry(rule);
		err == nil || !strings.Contains(err.Error(), "unknown scope") {
		t.Fatalf("NewRegistry() error = %v, want an unknown scope", err)
	}
}

type scopedRule struct {
	contextKeyRule
}

func (r scopedRule) Metadata() Metadata {
	metadata := r.contextKeyRule.Metadata()
	metadata.Scope = "module"
	return metadata
}
