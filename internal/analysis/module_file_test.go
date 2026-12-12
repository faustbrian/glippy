package analysis_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/config"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// requireLineCheck reports every direct requirement and rejects a policy that
// names entrypoints, as a go.mod policy factory validates its keys.
func requireLineCheck(configured policy.Policy) (modulefile.Check, error) {
	if len(configured.Entrypoints) != 0 {
		return nil, errors.New("entrypoints are not module paths")
	}
	return func(file *modfile.File) ([]modulefile.Finding, error) {
		var findings []modulefile.Finding
		for _, requirement := range file.Require {
			if requirement.Indirect {
				continue
			}
			findings = append(
				findings,
				modulefile.Finding{
					Start: requirement.Syntax.Start.Byte,
					End: requirement.Syntax.End.Byte,
					Message: "architecture/require-line: requires " +
						requirement.Mod.Path,
				},
			)
		}
		return findings, nil
	}, nil
}

func moduleFileMetadata(id string) rules.Metadata {
	metadata := analysisMetadata(id, rules.NodeFile, true)
	metadata.Presets = []rules.Preset{rules.PresetPolicy}
	metadata.Requirement = rules.RequireTypes
	return metadata
}

func moduleFileRegistry(t *testing.T) *rules.Registry {
	t.Helper()
	moduleRule, err := analysis.AdaptModuleFileRule(
		requireLineCheck,
		moduleFileMetadata("architecture/require-line"),
	)
	if err != nil {
		t.Fatal(err)
	}
	initRule, err := analysis.AdaptPolicyAnalyzerFactory(
		newInitPolicyAnalyzer,
		policyAdapterOptions("lifecycle/no-init"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(moduleRule, initRule)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

const moduleFileFixture = "// The service.\nmodule example.com/service\n\ngo 1.25\n\n" +
	"require (\n" +
	"\texample.com/legacy v1.0.0 // the old one\n" +
	"\n" +
	"\t//glippy:ignore architecture/require-line -- migrating\n" +
	"\texample.com/wrap v1.0.0\n" +
	")\n\n" +
	"replace (\n" +
	"\texample.com/legacy => ./legacy\n" +
	"\n" +
	"\texample.com/wrap => ./wrap\n" +
	")\n"

func writeModuleFileFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, contents := range
		map[string]string{
			"go.mod": moduleFileFixture,
			"service.go": "package service\n\nfunc init() {}\n",
			"legacy/go.mod": "module example.com/legacy\n\ngo 1.25\n",
			"wrap/go.mod": "module example.com/wrap\n\ngo 1.25\n",
		} {
		writeTypesFixture(t, filepath.Join(root, name), contents)
	}
	return root
}

func runModuleFileFixture(
	t *testing.T,
	root string,
	options analysis.RunOptions,
) (analysis.PackageResult, error) {
	t.Helper()
	options.Presets = []rules.Preset{}
	if options.Overrides == nil {
		options.Overrides = map[string]rules.Severity{
			"architecture/require-line": rules.SeverityWarn,
			"lifecycle/no-init": rules.SeverityWarn,
		}
	}
	return analysis.RunPackages(
		context.Background(),
		moduleFileRegistry(t),
		options,
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
}

func TestRunPackagesReportsGoModFindingsWithSuppressions(t *testing.T) {
	t.Parallel()

	root := writeModuleFileFixture(t)
	result, err := runModuleFileFixture(t, root, analysis.RunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	goModPath := filepath.Join(root, "go.mod")
	var moduleResult *analysis.Result
	var goResults int
	for index := range result.Files {
		if result.Files[index].ModuleFile {
			moduleResult = &result.Files[index]
		} else {
			goResults++
		}
	}
	if moduleResult == nil || goResults != 1 || moduleResult.Path != goModPath {
		t.Fatalf("Files = %#v", result.Files)
	}
	file, found := result.Sources.Lookup(goModPath)
	if !found ||
		file.Digest() != moduleResult.Digest ||
		string(file.Bytes()) != moduleFileFixture ||
		moduleResult.PackageID != "" {
		t.Fatalf("go.mod source = %v, %v; result %#v", file, found, moduleResult)
	}
	start := strings.Index(moduleFileFixture, "example.com/legacy v1.0.0")
	if len(moduleResult.Diagnostics) != 1 ||
		moduleResult.Diagnostics[0].RuleID != "architecture/require-line" ||
		moduleResult.Diagnostics[0].MessageKey != "architecture/require-line" ||
		moduleResult.Diagnostics[0].Severity != rules.SeverityWarn ||
		moduleResult.Diagnostics[0].Path != goModPath ||
		moduleResult.Diagnostics[0].Range !=
			(source.Range{
				Start: start,
				End: start + len("example.com/legacy v1.0.0"),
			}) ||
		moduleResult.Diagnostics[0].Message !=
			"architecture/require-line: requires example.com/legacy" {
		t.Fatalf("go.mod diagnostics = %#v", moduleResult.Diagnostics)
	}
	if len(moduleResult.Suppressed) != 1 ||
		moduleResult.Suppressed[0].Diagnostic.Message !=
			"architecture/require-line: requires example.com/wrap" ||
		len(moduleResult.SuppressionProblems) != 0 {
		t.Fatalf(
			"go.mod suppressions = %#v, problems %#v",
			moduleResult.Suppressed,
			moduleResult.SuppressionProblems,
		)
	}
}

func TestRunPackagesChecksGoModOnlyForSelectedRules(t *testing.T) {
	t.Parallel()

	root := writeModuleFileFixture(t)
	for name, options := range
		map[string]analysis.RunOptions{
			"rule off": {
				Overrides: map[string]rules.Severity{
					"lifecycle/no-init": rules.SeverityWarn,
				},
			},
			"path override": {
				PathRoot: root,
				PathOverrides: []config.LintOverride{
					{
						Paths: []string{"go.mod"},
						Rules: map[string]config.Severity{
							"architecture/require-line": config.SeverityOff,
						},
					},
				},
			},
		} {
		result, err := runModuleFileFixture(t, root, options)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, file := range result.Files {
			if file.ModuleFile && len(file.Diagnostics) != 0 {
				t.Fatalf("%s: go.mod diagnostics = %#v", name, file.Diagnostics)
			}
			if file.ModuleFile && name == "rule off" {
				t.Fatalf("%s: go.mod result without a go.mod rule", name)
			}
		}
	}
}

func TestRunPackagesRejectsGoModPolicyThatSkippedValidation(t *testing.T) {
	t.Parallel()

	_, err := runModuleFileFixture(
		t,
		writeModuleFileFixture(t),
		analysis.RunOptions{
			Policy: policy.Policy{Entrypoints: []string{"example.com/cmd"}},
		},
	)
	var policyError *analysis.PolicyError
	if !errors.As(err, &policyError) ||
		err.Error() !=
			"lint.policy: architecture/require-line: entrypoints are not module paths" {
		t.Fatalf("RunPackages() error = %v", err)
	}
}

func TestAdaptModuleFileRuleValidatesItsContract(t *testing.T) {
	t.Parallel()

	rule, err := analysis.AdaptModuleFileRule(
		requireLineCheck,
		moduleFileMetadata("architecture/require-line"),
	)
	if err != nil || rule.Metadata().ID != "architecture/require-line" {
		t.Fatalf("AdaptModuleFileRule() = %v, %v", rule, err)
	}
	invalid := func(policy.Policy) (modulefile.Check, error) {
		return nil, errors.New("rejected")
	}
	for _, test := range
		[]struct {
			name string
			factory analysis.ModuleFileCheckFactory
			mutate func(*rules.Metadata)
			want string
		}{
			{
				"nil factory",
				nil,
				func(*rules.Metadata) {},
				"adapt go.mod rule: nil factory",
			},
			{
				"preset",
				requireLineCheck,
				func(metadata *rules.Metadata) {
					metadata.Presets = []rules.Preset{rules.PresetCorrectness}
				},
				`adapt go.mod rule "architecture/require-line": metadata must belong only to the policy preset`,
			},
			{
				"tier",
				requireLineCheck,
				func(metadata *rules.Metadata) {
					metadata.Requirement = rules.RequireSyntax
				},
				`adapt go.mod rule "architecture/require-line": go.mod rules run at the types tier`,
			},
			{
				"options",
				requireLineCheck,
				func(metadata *rules.Metadata) {
					metadata.Options = []rules.OptionMetadata{{Name: "limit"}}
				},
				`adapt go.mod rule "architecture/require-line": go.mod rules take [lint.policy] and offer no fixes`,
			},
			{
				"fixes",
				requireLineCheck,
				func(metadata *rules.Metadata) {
					metadata.Fixes = []rules.FixMetadata{{Name: "drop"}}
				},
				`adapt go.mod rule "architecture/require-line": go.mod rules take [lint.policy] and offer no fixes`,
			},
			{
				"empty policy",
				invalid,
				func(*rules.Metadata) {},
				`adapt go.mod rule "architecture/require-line": the empty policy must be valid: lint.policy: architecture/require-line: rejected`,
			},
		} {
		metadata := moduleFileMetadata("architecture/require-line")
		test.mutate(&metadata)
		rule, err := analysis.AdaptModuleFileRule(test.factory, metadata)
		if rule != nil || err == nil || err.Error() != test.want {
			t.Fatalf(
				"%s: AdaptModuleFileRule() = %v, %v; want %q",
				test.name,
				rule,
				err,
				test.want,
			)
		}
	}
}

func TestPolicyValidatorConstructsGoModRules(t *testing.T) {
	t.Parallel()

	validate := analysis.PolicyValidator(moduleFileRegistry(t))
	if err := validate(policy.Policy{}); err != nil {
		t.Fatalf("valid policy error = %v", err)
	}
	err := validate(policy.Policy{Entrypoints: []string{"example.com/cmd"}})
	var policyError *analysis.PolicyError
	if !errors.As(err, &policyError) || policyError.RuleID != "architecture/require-line" {
		t.Fatalf("invalid policy error = %v", err)
	}
}

// TestRunModuleFileChecksOnlyGoModRules covers a selection that also holds a
// Go rule: the go.mod buffer gets only the go.mod rule's findings, with its
// suppressions.
func TestRunModuleFileChecksOnlyGoModRules(t *testing.T) {
	t.Parallel()

	registry := moduleFileRegistry(t)
	options := analysis.RunOptions{
		Presets: []rules.Preset{},
		Overrides: map[string]rules.Severity{
			"architecture/require-line": rules.SeverityWarn,
			"lifecycle/no-init": rules.SeverityWarn,
		},
	}
	resolution, err := options.RuleResolution()
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.ResolveOptions(resolution)
	if err != nil {
		t.Fatal(err)
	}
	if len(selection) != 2 {
		t.Fatalf("selection = %#v", selection)
	}
	path := filepath.Join(t.TempDir(), "go.mod")
	result, file, err := analysis.RunModuleFile(
		context.Background(),
		registry,
		options,
		selection,
		path,
		[]byte(moduleFileFixture),
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		!result.Files[0].ModuleFile ||
		result.Files[0].Path != path ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].RuleID != "architecture/require-line" ||
		!strings.Contains(result.Files[0].Diagnostics[0].Message, "example.com/legacy") ||
		len(result.Files[0].Suppressed) != 1 {
		t.Fatalf("RunModuleFile() = %#v", result.Files)
	}
	if retained, found := result.Sources.Lookup(path);
		!found || retained != file || file.Path() != path {
		t.Fatalf("RunModuleFile() sources = %#v", result.Sources.Paths())
	}
}

func TestRunModuleFileWithoutGoModRulesOrWithBrokenText(t *testing.T) {
	t.Parallel()

	registry := moduleFileRegistry(t)
	run := func(
		overrides map[string]rules.Severity,
		text string,
	) (analysis.PackageResult, *source.File, error) {
		options := analysis.RunOptions{Presets: []rules.Preset{}, Overrides: overrides}
		resolution, err := options.RuleResolution()
		if err != nil {
			t.Fatal(err)
		}
		selection, err := registry.ResolveOptions(resolution)
		if err != nil {
			t.Fatal(err)
		}
		return analysis.RunModuleFile(
			context.Background(),
			registry,
			options,
			selection,
			filepath.Join(t.TempDir(), "go.mod"),
			[]byte(text),
		)
	}
	result, file, err := run(
		map[string]rules.Severity{"lifecycle/no-init": rules.SeverityWarn},
		moduleFileFixture,
	)
	if err != nil || file != nil || len(result.Files) != 0 {
		t.Fatalf(
			"RunModuleFile() without go.mod rules = %#v, %v, %v",
			result.Files,
			file,
			err,
		)
	}
	_, file, err = run(
		map[string]rules.Severity{"architecture/require-line": rules.SeverityWarn},
		"module (\n",
	)
	if err == nil || file != nil || !strings.Contains(err.Error(), "parse go.mod") {
		t.Fatalf("RunModuleFile() with broken text = %v, %v", file, err)
	}
}
