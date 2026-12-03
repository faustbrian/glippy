package analysis_test

import (
	"context"
	"errors"
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/rules"
)

// newInitPolicyAnalyzer mirrors a go-analysis New(Options) constructor: it
// reports package init functions outside policy.InitPackages and rejects a
// policy entry that is not an import path.
func newInitPolicyAnalyzer(configured policy.Policy) (*goanalysis.Analyzer, error) {
	allowed := make(map[string]struct{}, len(configured.InitPackages))
	for _, packagePath := range configured.InitPackages {
		if packagePath == "" || strings.Contains(packagePath, " ") {
			return nil, errors.New("init-packages entries must be import paths")
		}
		allowed[packagePath] = struct{}{}
	}
	return &goanalysis.Analyzer{
		Name: "noinit",
		Doc: "Package init hides ordering, failure, and lifecycle ownership.",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if _, ok := allowed[pass.Pkg.Path()]; ok {
				return nil, nil
			}
			for _, file := range pass.Files {
				for _, declaration := range file.Decls {
					function, ok := declaration.(*ast.FuncDecl)
					if ok && function.Name.Name == "init" {
						pass.Reportf(
							function.Name.Pos(),
							"lifecycle/no-init: package init hides construction and lifecycle ownership",
						)
					}
				}
			}
			return nil, nil
		},
	}, nil
}

func policyAdapterOptions(id string) analysis.AnalyzerAdapterOptions {
	metadata := analysisMetadata(id, rules.NodeFile, true)
	metadata.Presets = []rules.Preset{rules.PresetPolicy}
	metadata.Requirement = rules.RequireTypes
	return analysis.AnalyzerAdapterOptions{Metadata: metadata, ReadOnlyAudited: true}
}

func TestAdaptPolicyAnalyzerFactoryRejectsNonPolicyContracts(t *testing.T) {
	t.Parallel()

	syntaxTier := policyAdapterOptions("lifecycle/no-init")
	syntaxTier.Metadata.Requirement = rules.RequireSyntax
	nativeGroup := policyAdapterOptions("no-init")
	nativeGroup.Metadata.Presets = []rules.Preset{rules.PresetCorrectness}
	withOptions := policyAdapterOptions("lifecycle/no-init")
	withOptions.Metadata.Options = []rules.OptionMetadata{
		{Name: "enabled", Summary: "enable reporting", Kind: rules.OptionBoolean},
	}
	notGenerated := policyAdapterOptions("lifecycle/no-init")
	notGenerated.Metadata.RunOnGenerated = false
	unaudited := policyAdapterOptions("lifecycle/no-init")
	unaudited.ReadOnlyAudited = false
	invalidEmptyPolicy := func(policy.Policy) (*goanalysis.Analyzer, error) {
		return nil, errors.New("entrypoints are required")
	}
	factBearing := func(policy.Policy) (*goanalysis.Analyzer, error) {
		fresh := *pkgfactanalyzer.Analyzer
		fresh.Requires = nil
		return &fresh, nil
	}
	tests := []struct {
		name string
		factory analysis.PolicyAnalyzerFactory
		options analysis.AnalyzerAdapterOptions
		want string
	}{
		{
			name: "nil factory",
			options: policyAdapterOptions("lifecycle/no-init"),
			want: "adapt policy analyzer: nil factory",
		},
		{
			name: "native preset",
			factory: newInitPolicyAnalyzer,
			options: nativeGroup,
			want: `adapt policy analyzer "no-init": metadata must belong only to the policy preset`,
		},
		{
			name: "syntax tier",
			factory: newInitPolicyAnalyzer,
			options: syntaxTier,
			want: `adapt policy analyzer "lifecycle/no-init": policy rules run at the types tier`,
		},
		{
			name: "generated files excluded",
			factory: newInitPolicyAnalyzer,
			options: notGenerated,
			want: `adapt policy analyzer "lifecycle/no-init": policy rules analyze generated files`,
		},
		{
			name: "rule options",
			factory: newInitPolicyAnalyzer,
			options: withOptions,
			want: `adapt policy analyzer "lifecycle/no-init": policy rules take [lint.policy], not rule options`,
		},
		{
			name: "invalid empty policy",
			factory: invalidEmptyPolicy,
			options: policyAdapterOptions("lifecycle/no-init"),
			want: `adapt policy analyzer "lifecycle/no-init": the empty policy must be valid: entrypoints are required`,
		},
		{
			name: "unaudited typed analyzer",
			factory: newInitPolicyAnalyzer,
			options: unaudited,
			want: "typed package execution requires a read-only analyzer audit",
		},
		{
			name: "fact-bearing analyzer",
			factory: factBearing,
			options: policyAdapterOptions("lifecycle/pkgfact"),
			want: `adapt policy analyzer "lifecycle/pkgfact": policy rules must not use facts`,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				_, err := analysis.AdaptPolicyAnalyzerFactory(
					test.factory,
					test.options,
				)
				if err == nil || !strings.Contains(err.Error(), test.want) {
					t.Fatalf(
						"AdaptPolicyAnalyzerFactory() error = %v, want %q",
						err,
						test.want,
					)
				}
			},
		)
	}
}

func TestPolicyAnalyzerUsesConfiguredPolicyAndSkipsTestVariants(t *testing.T) {
	t.Parallel()

	adapted, err := analysis.AdaptPolicyAnalyzerFactory(
		newInitPolicyAnalyzer,
		policyAdapterOptions("lifecycle/no-init"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/policyinit\n\ngo 1.26.0\n",
	)
	productionPath := filepath.Join(root, "runtime.go")
	writeTypesFixture(t, productionPath, "package policyinit\n\nfunc init() {}\n")
	writeTypesFixture(
		t,
		filepath.Join(root, "runtime_internal_test.go"),
		"package policyinit\n\nfunc init() {}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "runtime_test.go"),
		"package policyinit_test\n\nfunc init() {}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "testonly", "only_test.go"),
		"package testonly\n\nfunc init() {}\n",
	)
	run := func(configured policy.Policy, patterns ...string) []string {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Presets: []rules.Preset{},
				Overrides: map[string]rules.Severity{
					"lifecycle/no-init": rules.SeverityWarn,
				},
				Policy: configured,
			},
			analysis.PackageLoadOptions{
				Dir: root,
				Patterns: patterns,
				Tests: true,
				ModuleMode: analysis.ModuleReadonly,
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
			t.Fatalf("RunPackages() problems = %#v", result)
		}
		var paths []string
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				paths = append(paths, diagnostic.Path)
			}
		}
		slices.Sort(paths)
		return paths
	}

	if got := run(policy.Policy{}, "./..."); !slices.Equal(got, []string{productionPath}) {
		t.Fatalf("empty policy diagnostics = %v, want only %s", got, productionPath)
	}
	// A single test-file input loads only the augmented test variant, which
	// then owns the production file; its policy findings must not be lost.
	testFileQuery := "file=" + filepath.Join(root, "runtime_internal_test.go")
	if got := run(policy.Policy{}, testFileQuery);
		!slices.Equal(got, []string{productionPath}) {
		t.Fatalf("test-file input diagnostics = %v, want only %s", got, productionPath)
	}
	allowed := policy.Policy{InitPackages: []string{"example.com/policyinit"}}
	if got := run(allowed, "./..."); len(got) != 0 {
		t.Fatalf("allowed init package diagnostics = %v", got)
	}
}

func TestPolicyValidatorConstructsEveryPolicyRule(t *testing.T) {
	t.Parallel()

	adapted, err := analysis.AdaptPolicyAnalyzerFactory(
		newInitPolicyAnalyzer,
		policyAdapterOptions("lifecycle/no-init"),
	)
	if err != nil {
		t.Fatal(err)
	}
	plain := func(name string) *goanalysis.Analyzer {
		return &goanalysis.Analyzer{
			Name: name,
			Doc: "reports nothing",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
	}
	typedNative, err := analysis.AdaptAnalyzer(plain("typednative"), policyNativeOptions())
	if err != nil {
		t.Fatal(err)
	}
	syntaxNative, err := analysis.AdaptAnalyzer(
		plain("syntaxnative"),
		adapterOptions("syntax-native"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted, typedNative, syntaxNative)
	if err != nil {
		t.Fatal(err)
	}
	validate := analysis.PolicyValidator(registry)
	if err := validate(policy.Policy{InitPackages: []string{"example.com/runtime"}});
		err != nil {
		t.Fatalf("valid policy error = %v", err)
	}
	err = validate(policy.Policy{InitPackages: []string{"not a path"}})
	var policyError *analysis.PolicyError
	if !errors.As(err, &policyError) ||
		policyError.RuleID != "lifecycle/no-init" ||
		err.Error() !=
			"lint.policy: lifecycle/no-init: init-packages entries must be import paths" ||
		errors.Unwrap(err) == nil {
		t.Fatalf("invalid policy error = %#v", err)
	}
}

func policyNativeOptions() analysis.AnalyzerAdapterOptions {
	options := adapterOptions("inspect-native")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	return options
}

func TestPolicyAnalyzerFactoryFailuresAreContained(t *testing.T) {
	t.Parallel()

	calls := 0
	unstable := func(configured policy.Policy) (*goanalysis.Analyzer, error) {
		calls++
		if len(configured.Entrypoints) == 0 {
			return newInitPolicyAnalyzer(configured)
		}
		if configured.Entrypoints[0] == "panic" {
			panic("constructor failed")
		}
		renamed, err := newInitPolicyAnalyzer(configured)
		renamed.Name = "renamed"
		return renamed, err
	}
	adapted, err := analysis.AdaptPolicyAnalyzerFactory(
		unstable,
		policyAdapterOptions("lifecycle/no-init"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	validate := analysis.PolicyValidator(registry)
	err = validate(policy.Policy{Entrypoints: []string{"panic"}})
	if err == nil ||
		err.Error() !=
			"lint.policy: lifecycle/no-init: factory panicked: constructor failed" {
		t.Fatalf("panicking factory error = %v", err)
	}
	err = validate(policy.Policy{Entrypoints: []string{"example.com/cmd"}})
	if err == nil ||
		!strings.HasPrefix(err.Error(), "lint.policy: lifecycle/no-init: ") ||
		!strings.Contains(err.Error(), `returned analyzer "renamed"; want "noinit"`) {
		t.Fatalf("drifting factory error = %v", err)
	}
	if calls < 4 {
		t.Fatalf("factory calls = %d, want admission and validation calls", calls)
	}
}

func TestRunPackagesRejectsPolicyThatSkippedValidation(t *testing.T) {
	t.Parallel()

	adapted, err := analysis.AdaptPolicyAnalyzerFactory(
		newInitPolicyAnalyzer,
		policyAdapterOptions("lifecycle/no-init"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/policyrun\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "runtime.go"), "package policyrun\n")
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"lifecycle/no-init": rules.SeverityError,
			},
			Policy: policy.Policy{InitPackages: []string{"not a path"}},
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	var policyError *analysis.PolicyError
	if !errors.As(err, &policyError) || policyError.RuleID != "lifecycle/no-init" {
		t.Fatalf("RunPackages() error = %v, want a policy error", err)
	}
}
