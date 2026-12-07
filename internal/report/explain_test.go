package report_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/report"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

type documentedRule struct {
	metadata rules.Metadata
}

func TestRenderRuleTextKeepsEmptyContractsAndDeprecationVisible(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "deprecated-rule",
				Summary: "reports a deprecated pattern",
				Documentation: "Use the replacement rule for new code.",
				DefaultSeverity: rules.SeverityOff,
				Presets: []rules.Preset{rules.PresetMigration},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireLexical,
				Categories: []rules.Category{rules.CategoryMigration},
				Deprecation: &rules.Deprecation{
					Since: "1.3",
					Replacement: "replacement-rule",
					Message: "use the replacement rule",
				},
				Examples: []rules.Example{{Incorrect: "old()", Correct: "new()"}},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	output, found := report.RenderRuleText(registry, "deprecated-rule")
	if !found {
		t.Fatal("RenderRuleText() did not find the deprecated rule")
	}
	for _, contract := range
		[]string{
			"node interests: none\n",
			"deprecated since 1.3: use the replacement rule\n",
			"replacement: replacement-rule\n",
			"fixes:\n  none\n",
			"configuration:\n  none\n",
			"known limitations:\n  none documented\n",
			"examples:\n  example 1\n",
		} {
		if !strings.Contains(string(output), contract) {
			t.Fatalf(
				"RenderRuleText() output does not contain %q:\n%s",
				contract,
				output,
			)
		}
	}
}

func (r documentedRule) Metadata() rules.Metadata {
	return r.metadata
}

func TestRenderRuleTextIncludesTypeErrorPolicy(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "typed-rule",
				Summary: "reports a typed defect",
				Documentation: "Runs when partial type information is sufficient.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
				RunDespiteTypeErrors: true,
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	output, found := report.RenderRuleText(registry, "typed-rule")
	if !found || !strings.Contains(string(output), "type-error packages: included\n") {
		t.Fatalf("RenderRuleText() = %q, %t", output, found)
	}
}

func TestRenderRuleTextIncludesDependencySyntaxPolicy(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		packageDocumentedRule{
			metadata: rules.Metadata{
				ID: "dependency-rule",
				Summary: "reports a dependency-aware defect",
				Documentation: "Inspects dependency syntax through the shared package graph.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireTypes,
				RequiresDependencySyntax: true,
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	output, found := report.RenderRuleText(registry, "dependency-rule")
	if !found || !strings.Contains(string(output), "dependency syntax: required\n") {
		t.Fatalf("RenderRuleText() = %q, %t", output, found)
	}
}

func TestRenderRuleTextIncludesEffectFactPolicy(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "effect-rule",
				Summary: "reports an interprocedural defect",
				Documentation: "Consumes stable imported function effects.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireControlFlow,
				RequiresEffectFacts: true,
				Categories: []rules.Category{rules.CategoryCorrectness},
				Examples: []rules.Example{{Incorrect: "bad()", Correct: "good()"}},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	output, found := report.RenderRuleText(registry, "effect-rule")
	if !found || !strings.Contains(string(output), "effect facts: required\n") {
		t.Fatalf("RenderRuleText() = %q, %t", output, found)
	}
	encoded, found, err := report.RenderRuleJSON(registry, "effect-rule")
	if err != nil ||
		!found ||
		!strings.Contains(string(encoded), `"requires_effect_facts": true`) {
		t.Fatalf("RenderRuleJSON() = %q, %t, %v", encoded, found, err)
	}
}

type packageDocumentedRule struct {
	metadata rules.Metadata
}

func (r packageDocumentedRule) Metadata() rules.Metadata {
	return r.metadata
}

func (r packageDocumentedRule) RunPackage(*rules.PackageContext) ([]rules.PackageFinding, error) {
	return nil, nil
}

func TestRenderRuleTextUsesCanonicalMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "example-rule",
				Summary: "reports one observable defect",
				Documentation: "Reports calls whose result is ignored.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness},
				MinimumGoVersion: "1.22",
				Requirement: rules.RequireSyntax,
				NodeInterests: []rules.NodeKind{rules.NodeCallExpr},
				RunOnGenerated: false,
				Categories: []rules.Category{rules.CategoryCorrectness},
				Fixes: []rules.FixMetadata{
					{
						Name: "rewrite",
						Description: "replace the ignored call",
						Safety: rules.FixSafe,
					},
				},
				Options: []rules.OptionMetadata{
					{
						Name: "maximum",
						Summary: "maximum permitted complexity",
						Kind: rules.OptionInteger,
						Required: false,
						Default: reportOptionValue(rules.IntegerOption(15)),
						Minimum: reportInt64Pointer(1),
						Maximum: reportInt64Pointer(1000),
					},
					{
						Name: "checks",
						Summary: "checks to run",
						Kind: rules.OptionStrings,
						Default: reportOptionValue(
							rules.StringsOption([]string{"first"}),
						),
						Choices: []string{"first", "second"},
					},
				},
				KnownLimitations: []string{"does not inspect generated files"},
				Examples: []rules.Example{
					{
						Title: "ignored result",
						Incorrect: "target()\n",
						Correct: "_ = target()\n",
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	got, found := report.RenderRuleText(registry, "example-rule")
	if !found {
		t.Fatal("RenderRuleText() did not find the registered rule")
	}
	want := "example-rule\n" +
		"reports one observable defect\n\n" +
		"Reports calls whose result is ignored.\n\n" +
		"default severity: warn\n" +
		"presets: correctness\n" +
		"minimum Go: 1.22\n" +
		"analysis tier: syntax\n" +
		"node interests: call-expr\n" +
		"dependency syntax: not required\n" +
		"effect facts: not required\n" +
		"generated files: excluded\n" +
		"type-error packages: not applicable\n" +
		"categories: correctness\n" +
		"target matrix: union\n\n" +
		"fixes:\n" +
		"  rewrite [safe]: replace the ignored call\n\n" +
		"configuration:\n" +
		"  maximum (integer, optional, default 15, range 1..1000): maximum permitted complexity\n" +
		"  checks (strings, optional, default [\"first\"], one of first, second): checks to run\n\n" +
		"known limitations:\n" +
		"  - does not inspect generated files\n\n" +
		"examples:\n" +
		"  ignored result\n" +
		"    incorrect:\n" +
		"      target()\n" +
		"    correct:\n" +
		"      _ = target()\n"
	if string(got) != want {
		t.Fatalf("RenderRuleText() =\n%s\nwant:\n%s", got, want)
	}
	if _, found := report.RenderRuleText(registry, "missing-rule"); found {
		t.Fatal("RenderRuleText() found an unknown rule")
	}
}

func reportOptionValue(value rules.OptionValue) *rules.OptionValue {
	return &value
}

func reportInt64Pointer(value int64) *int64 {
	return &value
}

func TestRenderRuleCatalogMarkdownUsesCanonicalMetadataAndIDOrder(t *testing.T) {
	t.Parallel()
	if _, err := report.RenderRuleCatalogMarkdown(nil); err == nil {
		t.Fatal("RenderRuleCatalogMarkdown(nil) succeeded")
	}

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "zeta-rule",
				Summary: "reports the later rule",
				Documentation: "The later rule has no fixes or options.",
				DefaultSeverity: rules.SeverityOff,
				Presets: []rules.Preset{rules.PresetMigration},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireLexical,
				Categories: []rules.Category{rules.CategoryMigration},
				Examples: []rules.Example{{Incorrect: "old()", Correct: "new()"}},
			},
		},
		packageDocumentedRule{
			metadata: rules.Metadata{
				ID: "alpha-rule",
				Summary: "reports the first rule",
				Documentation: "The first rule exercises every documented metadata section.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetCorrectness, rules.PresetStyle},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireTypes,
				RequiresDependencySyntax: true,
				RunOnGenerated: true,
				RunDespiteTypeErrors: true,
				Categories: []rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySafety,
				},
				TargetMatrix: rules.TargetMatrixMerge{
					Intersect: true,
					PackageMessageKeys: []string{"unmatched", "unresolved"},
				},
				Fixes: []rules.FixMetadata{
					{
						Name: "rewrite",
						Description: "replace the defective expression",
						Safety: rules.FixSafe,
					},
				},
				Options: []rules.OptionMetadata{
					{
						Name: "allow-comment",
						Summary: "allow an explanatory comment",
						Kind: rules.OptionBoolean,
						Default: reportOptionValue(
							rules.BooleanOption(false),
						),
					},
					{
						Name: "checks",
						Summary: "checks to run",
						Kind: rules.OptionStrings,
						Default: reportOptionValue(
							rules.StringsOption(nil),
						),
						Choices: []string{"first", "second"},
					},
				},
				Deprecation: &rules.Deprecation{
					Since: "1.3",
					Replacement: "zeta-rule",
					Message: "use the later rule",
				},
				KnownLimitations: []string{"does not inspect dynamic calls"},
				Examples: []rules.Example{
					{
						Title: "Replace a call",
						Incorrect: "bad()",
						Correct: "good()",
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	got, err := report.RenderRuleCatalogMarkdown(registry)
	if err != nil {
		t.Fatal(err)
	}
	want := `# Lint Rules

<!-- Code generated by go generate ./internal/report; DO NOT EDIT. -->

This catalog is rendered from the same immutable rule metadata used by the
registry, scheduler, configuration decoder, and ` +
		"`glippy explain`" +
		`.
Preset membership and defaults are stable beginning with Glippy v1 and follow
the documented compatibility policy.

## Rules

- [alpha-rule](#alpha-rule)
- [zeta-rule](#zeta-rule)

## alpha-rule

reports the first rule

The first rule exercises every documented metadata section.

- Default severity: ` +
		"`warn`" +
		`
- Presets: ` +
		"`correctness`, `style`" +
		`
- Minimum Go: ` +
		"`1.25`" +
		`
- Analysis tier: types
- Node interests: none
- Dependency syntax: required
- Effect facts: not required
- Generated files: included
- Type-error packages: included
- Target matrix: intersection (per package: unmatched, unresolved)
- Categories: ` +
		"`correctness`, `safety`" +
		`

### Deprecation

- Since: ` +
		"`1.3`" +
		`
- Replacement: ` +
		"`zeta-rule`" +
		`
- Message: use the later rule

### Fixes

- ` +
		"`rewrite` (`safe`)" +
		`: replace the defective expression

### Configuration

- ` +
		"`allow-comment` (`boolean`; optional, default `false`)" +
		`: allow an explanatory comment
- ` +
		"`checks` (`strings`; optional, default `[]`, one of `first`, `second`)" +
		`: checks to run

### Known limitations

- does not inspect dynamic calls

### Example: Replace a call

**Incorrect**

` +
		"```go" +
		`
bad()
` +
		"```" +
		`

**Correct**

` +
		"```go" +
		`
good()
` +
		"```" +
		`

## zeta-rule

reports the later rule

The later rule has no fixes or options.

- Default severity: ` +
		"`off`" +
		`
- Presets: ` +
		"`migration`" +
		`
- Minimum Go: ` +
		"`1.25`" +
		`
- Analysis tier: lexical source
- Node interests: none
- Dependency syntax: not required
- Effect facts: not required
- Generated files: excluded
- Type-error packages: not applicable
- Target matrix: union
- Categories: ` +
		"`migration`" +
		`

### Fixes

None.

### Configuration

None.

### Known limitations

None documented.

### Example 1

**Incorrect**

` +
		"```go" +
		`
old()
` +
		"```" +
		`

**Correct**

` +
		"```go" +
		`
new()
` +
		"```" +
		`
`
	if string(got) != want {
		t.Fatalf("RenderRuleCatalogMarkdown() =\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderRuleCatalogMarkdownProtectsExampleCodeFences(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "fenced-example",
				Summary: "documents source containing Markdown fences",
				Documentation: "The source remains one intact Go code block.",
				DefaultSeverity: rules.SeverityOff,
				Presets: []rules.Preset{rules.PresetMigration},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireLexical,
				Categories: []rules.Category{rules.CategoryMigration},
				Examples: []rules.Example{
					{
						Incorrect: "var value = \"```\"",
						Correct: "var value = \"safe\"",
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	output, err := report.RenderRuleCatalogMarkdown(registry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(output), "````go\nvar value = \"```\"\n````\n") {
		t.Fatalf("RenderRuleCatalogMarkdown() did not protect its Go fence:\n%s", output)
	}
}

func TestPublishedRuleCatalogIsCurrent(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want, err := report.RenderRuleCatalogMarkdown(registry)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../docs/lint-rules.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("docs/lint-rules.md is stale; run go generate ./internal/report")
	}
}

func TestPublishedRuleIndexIsCurrent(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	want, err := report.RenderRuleIndexMarkdown(registry)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../docs/rules.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("docs/rules.md is stale; run go generate ./internal/report")
	}
}

func TestRenderRuleIndexMarkdownDerivesGroupNotesFromProfiles(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "two-group-rule",
				Summary: "reports a pattern in two groups",
				Documentation: "The rule belongs to suspicious and pedantic.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{
					rules.PresetSuspicious,
					rules.PresetPedantic,
				},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireLexical,
				Categories: []rules.Category{rules.CategorySuspicious},
				Examples: []rules.Example{
					{Incorrect: "old()", Correct: "current()"},
				},
			},
		},
		documentedRule{
			metadata: rules.Metadata{
				ID: "migration-only-rule",
				Summary: "reports an old API",
				Documentation: "The rule belongs only to migration.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetMigration},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireLexical,
				Categories: []rules.Category{rules.CategoryMigration},
				Examples: []rules.Example{
					{Incorrect: "old()", Correct: "current()"},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	output, err := report.RenderRuleIndexMarkdown(registry)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(output)), " ")
	for _, want := range
		[]string{
			"## pedantic Stricter simplifications and conventions. The `pedantic` profile " +
				"enables the whole group. The `strict` profile enables some of its rules.",
			"## suspicious Code that is probably wrong. The `strict` and `pedantic` profiles " +
				"enable the whole group.",
			"| [`two-group-rule`](lint-rules.md#two-group-rule) | `strict`, `pedantic` | none |",
			"## migration Rules that help move code to newer APIs. No profile enables this " +
				"group. The group cannot be selected as a whole;",
			"| [`migration-only-rule`](lint-rules.md#migration-only-rule) | none | none |",
		} {
		if !strings.Contains(text, want) {
			t.Fatalf("RenderRuleIndexMarkdown() lacks %q:\n%s", want, output)
		}
	}
}

func TestRenderRuleCatalogMarkdownLinksPolicyRulesToGitHubHeadingIDs(t *testing.T) {
	t.Parallel()

	registry, err := rules.NewRegistry(
		documentedRule{
			metadata: rules.Metadata{
				ID: "lifecycle/no-init",
				Summary: "reports package init functions",
				Documentation: "Package init hides ordering and lifecycle ownership.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetPolicy},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireLexical,
				Categories: []rules.Category{rules.CategoryMaintainability},
				Examples: []rules.Example{
					{
						Incorrect: "func init() {}",
						Correct: "func New() *Runtime",
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	got, err := report.RenderRuleCatalogMarkdown(registry)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range
		[]string{"- [lifecycle/no-init](#lifecycleno-init)\n", "## lifecycle/no-init\n"} {
		if !strings.Contains(string(got), want) {
			t.Fatalf("RenderRuleCatalogMarkdown() missing %q:\n%s", want, got)
		}
	}
	if anchor := report.RuleDocumentationAnchor("nil-error-wrap"); anchor != "nil-error-wrap" {
		t.Fatalf("RuleDocumentationAnchor(native) = %q", anchor)
	}
}

func TestRenderRuleJSONIncludesTargetMatrixMerge(t *testing.T) {
	t.Parallel()

	metadata := rules.Metadata{
		ID: "matrix-rule",
		Summary: "reports unused code",
		Documentation: "Reports code no target uses.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireTypes,
		Categories: []rules.Category{rules.CategoryMaintainability},
		TargetMatrix: rules.TargetMatrixMerge{
			Intersect: true,
			PackageMessageKeys: []string{"unmatched-root"},
		},
		Examples: []rules.Example{
			{Incorrect: "func unused() {}", Correct: "func used() {}"},
		},
	}
	registry, err := rules.NewRegistry(packageDocumentedRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}
	encoded, found, err := report.RenderRuleJSON(registry, "matrix-rule")
	want := `"target_matrix": {
      "merge": "intersection",
      "package_message_keys": [
        "unmatched-root"
      ]
    },`
	if err != nil || !found || !strings.Contains(string(encoded), want) {
		t.Fatalf("RenderRuleJSON() = %s, %t, %v", encoded, found, err)
	}
	metadata.ID = "union-rule"
	metadata.TargetMatrix = rules.TargetMatrixMerge{}
	registry, err = rules.NewRegistry(packageDocumentedRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}
	encoded, found, err = report.RenderRuleJSON(registry, "union-rule")
	want = `"target_matrix": {
      "merge": "union",
      "package_message_keys": []
    },`
	if err != nil || !found || !strings.Contains(string(encoded), want) {
		t.Fatalf("RenderRuleJSON() = %s, %t, %v", encoded, found, err)
	}
}

func TestRenderRuleJSONIncludesOptionChoices(t *testing.T) {
	t.Parallel()

	metadata := rules.Metadata{
		ID: "choice-rule",
		Summary: "reports selected checks",
		Documentation: "Reports the selected checks.",
		DefaultSeverity: rules.SeverityWarn,
		Presets: []rules.Preset{rules.PresetCorrectness},
		MinimumGoVersion: "1.22",
		Requirement: rules.RequireTypes,
		Categories: []rules.Category{rules.CategoryCorrectness},
		Options: []rules.OptionMetadata{
			{
				Name: "checks",
				Summary: "checks to run",
				Kind: rules.OptionStrings,
				Default: reportOptionValue(rules.StringsOption([]string{"first"})),
				Choices: []string{"first", "second"},
			},
			{
				Name: "limit",
				Summary: "a limit",
				Kind: rules.OptionInteger,
				Default: reportOptionValue(rules.IntegerOption(3)),
			},
		},
		Examples: []rules.Example{{Incorrect: "old()", Correct: "new()"}},
	}
	registry, err := rules.NewRegistry(packageDocumentedRule{metadata: metadata})
	if err != nil {
		t.Fatal(err)
	}
	encoded, found, err := report.RenderRuleJSON(registry, "choice-rule")
	want := `"default": "[\"first\"]",
        "choices": [
          "first",
          "second"
        ]
      },
      {
        "name": "limit",
        "summary": "a limit",
        "kind": "integer",
        "required": false,
        "default": "3"
      }`
	if err != nil || !found || !strings.Contains(string(encoded), want) {
		t.Fatalf("RenderRuleJSON() = %s, %t, %v", encoded, found, err)
	}
}
