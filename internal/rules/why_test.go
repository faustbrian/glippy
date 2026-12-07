package rules_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestRegistryWithWhySetsAndValidatesWhyLines(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewDefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	withWhy, err := registry.WithWhy(
		map[string]string{
			"context-key": "a built-in key type collides with other packages",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := withWhy.Metadata("context-key")
	original, _ := registry.Metadata("context-key")
	if metadata.Why != "a built-in key type collides with other packages" ||
		original.Why != "" {
		t.Fatalf("WithWhy() why = %q, original %q", metadata.Why, original.Why)
	}
	if ids := withWhy.IDs(); len(ids) != len(registry.IDs()) {
		t.Fatalf("WithWhy() ids = %v", ids)
	}
	for line, want := range
		map[string]string{
			"": "non-empty",
			" padded": "non-empty",
			"two\nlines": "one line",
			strings.Repeat("x", 131): "at most 130",
			"ends with a period.": "period",
			"one sentence. Then another": "one sentence",
		} {
		_, err := registry.WithWhy(map[string]string{"context-key": line})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("WithWhy(%q) error = %v, want %q", line, err, want)
		}
	}
	if _, err := registry.WithWhy(map[string]string{"missing": "why"});
		err == nil || !strings.Contains(err.Error(), "unknown rule") {
		t.Fatalf("WithWhy(unknown) error = %v", err)
	}
	if _, err := withWhy.WithWhy(map[string]string{"context-key": "again"});
		err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("WithWhy(twice) error = %v", err)
	}
}

func TestRegistryValidatesWhyInRuleMetadata(t *testing.T) {
	t.Parallel()

	metadata := validMetadata("why-rule")
	metadata.Requirement = rules.RequireTypes
	metadata.NodeInterests = nil
	metadata.Why = "ends with a period."
	if _, err := rules.NewRegistry(packageMetadataRule{metadata: metadata});
		err == nil ||
			!strings.Contains(err.Error(), "why-rule: why must not end with a period") {
		t.Fatalf("NewRegistry(invalid why) error = %v", err)
	}
	metadata.Why = "a valid reason"
	registry, err := rules.NewRegistry(packageMetadataRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.WithWhy(map[string]string{"why-rule": "another reason"});
		err == nil || !strings.Contains(err.Error(), "already") {
		t.Fatalf("WithWhy(metadata why) error = %v", err)
	}
}
