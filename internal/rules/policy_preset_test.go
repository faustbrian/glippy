package rules_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func policyMetadata(id string) rules.Metadata {
	metadata := validMetadata(id)
	metadata.Presets = []rules.Preset{rules.PresetPolicy}
	return metadata
}

func TestRegistryValidatesPolicyRuleIDShape(t *testing.T) {
	t.Parallel()

	nativeWithPrefix := validMetadata("lifecycle/no-init")
	policyWithoutPrefix := policyMetadata("no-init")
	policyWithTwoPrefixes := policyMetadata("org/lifecycle/no-init")
	policyWithUppercase := policyMetadata("Lifecycle/no-init")
	policyInTwoGroups := policyMetadata("lifecycle/no-init")
	policyInTwoGroups.Presets = []rules.Preset{rules.PresetPolicy, rules.PresetStyle}
	tests := []struct {
		name string
		metadata rules.Metadata
		want string
	}{
		{
			name: "native rule with category prefix",
			metadata: nativeWithPrefix,
			want: `invalid rule ID "lifecycle/no-init"`,
		},
		{
			name: "policy rule without category prefix",
			metadata: policyWithoutPrefix,
			want: `invalid policy rule ID "no-init"`,
		},
		{
			name: "policy rule with nested prefix",
			metadata: policyWithTwoPrefixes,
			want: `invalid policy rule ID "org/lifecycle/no-init"`,
		},
		{
			name: "policy rule with uppercase category",
			metadata: policyWithUppercase,
			want: `invalid policy rule ID "Lifecycle/no-init"`,
		},
		{
			name: "policy rule in another group",
			metadata: policyInTwoGroups,
			want: "lifecycle/no-init: a policy rule must belong only to the policy preset",
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				_, err := rules.NewRegistry(metadataRule{metadata: test.metadata})
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf(
						"NewRegistry() error = %v, want %q",
						err,
						test.want,
					)
				}
			},
		)
	}

	registry, err := rules.NewRegistry(
		metadataRule{metadata: policyMetadata("lifecycle/no-init")},
		metadataRule{metadata: policyMetadata("security/sensitive-sink")},
	)
	if err != nil {
		t.Fatalf("NewRegistry() rejected valid policy rule IDs: %v", err)
	}
	if got := registry.IDs();
		len(got) != 2 ||
			got[0] != "lifecycle/no-init" ||
			got[1] != "security/sensitive-sink" {
		t.Fatalf("IDs() = %v", got)
	}
}

func TestRegistrySelectsPolicyRulesOnlyByExactID(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		metadataRule{metadata: validMetadata("correctness-rule")},
		metadataRule{metadata: policyMetadata("lifecycle/no-init")},
		metadataRule{metadata: policyMetadata("security/sensitive-sink")},
	)
	if err != nil {
		t.Fatal(err)
	}

	defaultSelection, err := registry.ResolveOptions(
		rules.ResolveOptions{Presets: []rules.Preset{rules.PresetCorrectness}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(defaultSelection) != 1 || defaultSelection[0].ID != "correctness-rule" {
		t.Fatalf("correctness selection enabled policy rules: %#v", defaultSelection)
	}

	_, err = registry.ResolveOptions(
		rules.ResolveOptions{Presets: []rules.Preset{rules.PresetPolicy}},
	)
	if err == nil || err.Error() != "policy preset must be enabled rule by rule" {
		t.Fatalf("ResolveOptions(policy preset) error = %v", err)
	}

	exactSelection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Overrides: map[string]rules.Severity{
				"lifecycle/no-init": rules.SeverityError,
				"security/sensitive-sink": rules.SeverityWarn,
			},
			LintLevels: []rules.LintLevelDirective{
				{
					Level: rules.LintDeny,
					Targets: []string{"security/sensitive-sink"},
				},
			},
			Except: []string{"lifecycle/no-init"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(exactSelection) != 1 ||
		exactSelection[0].ID != "security/sensitive-sink" ||
		exactSelection[0].Severity != rules.SeverityError {
		t.Fatalf("exact policy selection = %#v", exactSelection)
	}
}

func TestRegistryOnlyFilterAcceptsPolicyRuleIDs(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		metadataRule{metadata: validMetadata("correctness-rule")},
		metadataRule{metadata: policyMetadata("lifecycle/no-init")},
	)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{rules.PresetCorrectness},
			Overrides: map[string]rules.Severity{
				"lifecycle/no-init": rules.SeverityWarn,
			},
			Only: []string{"lifecycle/no-init"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(selection) != 1 || selection[0].ID != "lifecycle/no-init" {
		t.Fatalf("Only selection = %#v", selection)
	}
}

func TestIsPolicyRuleIDMatchesOnlyCategoryPrefixedIDs(t *testing.T) {
	t.Parallel()

	for id, want := range
		map[string]bool{
			"lifecycle/no-init": true,
			"no-init": false,
			"a/b/c": false,
			"Lifecycle/no-init": false,
			"lifecycle/": false,
		} {
		if got := rules.IsPolicyRuleID(id); got != want {
			t.Fatalf("IsPolicyRuleID(%q) = %v, want %v", id, got, want)
		}
	}
}
