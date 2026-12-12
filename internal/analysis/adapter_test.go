package analysis_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
	inspect "golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	atomicanalyzer "golang.org/x/tools/go/analysis/passes/atomic"
	ctrlflowanalyzer "golang.org/x/tools/go/analysis/passes/ctrlflow"
	pkgfactanalyzer "golang.org/x/tools/go/analysis/passes/pkgfact"
	testsanalyzer "golang.org/x/tools/go/analysis/passes/tests"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/cache"
	"github.com/faustbrian/glippy/internal/policy/importgraph"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

type adapterFact struct{}

func (*adapterFact) AFact() {}

type panickingAdapterFlag struct{}

func (*panickingAdapterFlag) String() string {
	return ""
}

func (*panickingAdapterFlag) Set(string) error {
	return nil
}

func (*panickingAdapterFlag) Get() any {
	panic("getter failed")
}

type panickingSetAdapterFlag struct{}

func (*panickingSetAdapterFlag) String() string {
	return ""
}

func (*panickingSetAdapterFlag) Set(string) error {
	panic("set failed")
}

func (*panickingSetAdapterFlag) Get() any {
	return ""
}

type packageScopeFact struct {
	Value string
}

func (*packageScopeFact) AFact() {}

type nondeterministicPackageFact struct {
	encodings byte
}

func (*nondeterministicPackageFact) AFact() {}

func (f *nondeterministicPackageFact) GobEncode() ([]byte, error) {
	f.encodings++
	return []byte{f.encodings}, nil
}

func (*nondeterministicPackageFact) GobDecode([]byte) error {
	return nil
}

type packageFactAnalyzerRunnerFunc func(
	context.Context,
	analysis.PackageFactAnalyzerRequest,
) ([]analysis.PackageFactAnalyzerDiagnostic, error)

func (f packageFactAnalyzerRunnerFunc) RunPackageFactAnalyzer(
	ctx context.Context,
	request analysis.PackageFactAnalyzerRequest,
) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
	return f(ctx, request)
}

func TestAdaptAnalyzerRunsOnAnIsolatedSyntaxViewAndMapsDiagnostics(t *testing.T) {
	t.Parallel()

	input := `package sample

//glippy:ignore external-call -- accepted here
func suppressed() { target() }

func visible() { target() }
`
	file, err := source.Load("/project/source.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	upstream := &goanalysis.Analyzer{
		Name: "externalcall",
		Doc: "reports target calls",
		URL: "https://example.test/external-call",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.Pkg == nil ||
				pass.Pkg.Name() != "sample" ||
				pass.TypesInfo != nil ||
				pass.TypesSizes != nil ||
				len(pass.Files) != 1 ||
				len(pass.ResultOf) != 0 {
				return nil, errors.New(
					"adapter pass exposed an invalid syntax-only package",
				)
			}
			path := pass.Fset.PositionFor(pass.Files[0].Pos(), false).Filename
			contents, err := pass.ReadFile(path)
			if err != nil || string(contents) != input {
				return nil, errors.New(
					"adapter pass did not expose exact source bytes",
				)
			}
			contents[0] = 'X'
			contents, err = pass.ReadFile(path)
			if err != nil || string(contents) != input {
				return nil, errors.New("adapter pass exposed mutable source bytes")
			}
			if _, err := pass.ReadFile("/project/other.go"); err == nil {
				return nil, errors.New("adapter pass read an undeclared file")
			}
			calls := make([]*ast.CallExpr, 0, 2)
			ast.Inspect(
				pass.Files[0],
				func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if ok {
						calls = append(calls, call)
					}
					return true
				},
			)
			for index := len(calls) - 1; index >= 0; index-- {
				call := calls[index]
				pass.Report(
					goanalysis.Diagnostic{
						Pos: call.Pos(),
						End: call.End(),
						Category: "target-call",
						Message: "target call requires review",
						Related: []goanalysis.RelatedInformation{
							{
								Pos: call.Fun.Pos(),
								End: call.Fun.End(),
								Message: "called function",
							},
						},
						SuggestedFixes: []goanalysis.SuggestedFix{
							{
								Message: "Replace target call",
								TextEdits: []goanalysis.TextEdit{
									{
										Pos: call.Pos(),
										End: call.End(),
										NewText: []byte(
											"primary()",
										),
									},
								},
							},
						},
					},
				)
			}
			return nil, nil
		},
	}
	metadata := analysisMetadata("external-call", rules.NodeFile, false)
	adapted, err := analysis.AdaptAnalyzer(
		upstream,
		analysis.AnalyzerAdapterOptions{
			Metadata: metadata,
			SuggestedFixes: []analysis.AnalyzerFixMapping{
				{
					Message: "Replace target call",
					Name: "replace-target",
					Description: "replace the target call",
					RequiredImports: []rules.ImportRequirement{
						{Path: "example.com/primary", Name: "primary"},
					},
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}

	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Overrides: map[string]rules.Severity{"external-call": rules.SeverityError},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Suppressed) != 1 || len(result.Diagnostics) != 1 {
		t.Fatalf(
			"adapter diagnostics = visible %#v, suppressed %#v",
			result.Diagnostics,
			result.Suppressed,
		)
	}
	diagnostic := result.Diagnostics[0]
	visibleStart := strings.LastIndex(input, "target()")
	if diagnostic.RuleID != "external-call" ||
		diagnostic.Severity != rules.SeverityError ||
		diagnostic.MessageKey != "target-call" ||
		diagnostic.Range.Start != visibleStart ||
		len(diagnostic.Related) != 1 ||
		diagnostic.Related[0].Message != "called function" ||
		diagnostic.Help != "https://example.test/external-call#target-call" ||
		len(diagnostic.Fixes) != 1 ||
		diagnostic.Fixes[0].Name != "replace-target" ||
		diagnostic.Fixes[0].Safety != rules.FixSuggestion ||
		!reflect.DeepEqual(
			diagnostic.Fixes[0].RequiredImports,
			[]rules.ImportRequirement{{Path: "example.com/primary", Name: "primary"}},
		) ||
		len(diagnostic.Fixes[0].Edits) != 1 ||
		diagnostic.Fixes[0].Edits[0].NewText != "primary()" {
		t.Fatalf("adapter diagnostic = %#v", diagnostic)
	}
}

func TestAdaptAnalyzerFactoryBindsTypedOptionsToFreshSyntaxFlags(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{Name: "configured", Doc: "reports when enabled"}
		enabled := analyzer.Flags.Bool("enabled", false, "enable reporting")
		limit := analyzer.Flags.Int64("limit", 0, "required limit")
		analyzer.Run = func(pass *goanalysis.Pass) (any, error) {
			if *enabled && *limit == 12 {
				pass.Reportf(pass.Files[0].Name.Pos(), "enabled")
			}
			return nil, nil
		}
		return analyzer
	}
	options := adapterOptions("configured-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Required: true,
		},
		{
			Name: "limit",
			Summary: "required limit",
			Kind: rules.OptionInteger,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "configured", Flag: "enabled"},
		{Option: "limit", Analyzer: "configured", Flag: "limit"},
	}
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("configured.go", []byte("package configured\n"))
	if err != nil {
		t.Fatal(err)
	}
	run := func(enabled bool) analysis.Result {
		t.Helper()
		result, err := analysis.Run(
			context.Background(),
			file,
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				RuleOptions: map[string]rules.OptionSet{
					"configured-analyzer": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"enabled": rules.BooleanOption(enabled),
							"limit": rules.IntegerOption(12),
						},
					),
				},
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if enabled := run(true); len(enabled.Diagnostics) != 1 {
		t.Fatalf("enabled diagnostics = %#v", enabled.Diagnostics)
	}
	if disabled := run(false); len(disabled.Diagnostics) != 0 {
		t.Fatalf("disabled diagnostics = %#v", disabled.Diagnostics)
	}
}

func TestAdaptAnalyzerFactoryRejectsSharedAnalyzerInstances(t *testing.T) {
	t.Parallel()

	singleton := &goanalysis.Analyzer{
		Name: "shared",
		Doc: "must not be reused",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
	}
	singleton.Flags.Bool("enabled", false, "enable reporting")
	options := adapterOptions("shared-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "shared", Flag: "enabled"},
	}
	if _, err := analysis.AdaptAnalyzerFactory(
		func() *goanalysis.Analyzer {
			return singleton
		},
		options,
	);
		err == nil || !strings.Contains(err.Error(), "fresh analyzer graph") {
		t.Fatalf("AdaptAnalyzerFactory() shared instance error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryContainsFactoryPanics(t *testing.T) {
	t.Parallel()

	if _, err := analysis.AdaptAnalyzerFactory(
		func() *goanalysis.Analyzer {
			panic("factory failed")
		},
		adapterOptions("panicking-factory-analyzer"),
	);
		err == nil || !strings.Contains(err.Error(), "factory panicked: factory failed") {
		t.Fatalf("AdaptAnalyzerFactory() panic error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryRejectsUnstableAnalyzerContracts(t *testing.T) {
	t.Parallel()

	calls := 0
	factory := func() *goanalysis.Analyzer {
		calls++
		analyzer := &goanalysis.Analyzer{
			Name: "unstable",
			Doc: "must return one contract",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		if calls == 1 {
			analyzer.Flags.Bool("enabled", false, "enable reporting")
		}
		return analyzer
	}
	options := adapterOptions("unstable-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "unstable", Flag: "enabled"},
	}
	if _, err := analysis.AdaptAnalyzerFactory(factory, options);
		err == nil || !strings.Contains(err.Error(), "factory contract changed") {
		t.Fatalf("AdaptAnalyzerFactory() unstable contract error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryRejectsRuntimeContractDrift(t *testing.T) {
	t.Parallel()

	calls := 0
	factory := func() *goanalysis.Analyzer {
		calls++
		doc := "stable documentation"
		if calls >= 3 {
			doc = "drifted documentation"
		}
		analyzer := &goanalysis.Analyzer{
			Name: "runtimedrift",
			Doc: doc,
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		analyzer.Flags.Bool("enabled", false, "enable reporting")
		return analyzer
	}
	options := adapterOptions("runtime-drift-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "runtimedrift", Flag: "enabled"},
	}
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("runtime.go", []byte("package runtime\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			RuleOptions: map[string]rules.OptionSet{
				"runtime-drift-analyzer": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"enabled": rules.BooleanOption(true),
					},
				),
			},
		},
	)
	if err == nil || !strings.Contains(err.Error(), "factory contract changed") {
		t.Fatalf("Run() runtime contract error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryRejectsReusedAdmissionGraphAtRuntime(t *testing.T) {
	t.Parallel()

	var first *goanalysis.Analyzer
	calls := 0
	factory := func() *goanalysis.Analyzer {
		calls++
		if calls >= 3 {
			return first
		}
		analyzer := &goanalysis.Analyzer{
			Name: "reusedadmission",
			Doc: "must remain run local",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		analyzer.Flags.Bool("enabled", false, "enable reporting")
		if first == nil {
			first = analyzer
		}
		return analyzer
	}
	options := adapterOptions("reused-admission-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "reusedadmission", Flag: "enabled"},
	}
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("reused.go", []byte("package reused\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			RuleOptions: map[string]rules.OptionSet{
				"reused-admission-analyzer": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"enabled": rules.BooleanOption(true),
					},
				),
			},
		},
	)
	if err == nil || !strings.Contains(err.Error(), "reused an admission analyzer") {
		t.Fatalf("Run() reused admission error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryRejectsFlagKindMismatch(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{
			Name: "kindmismatch",
			Doc: "has a boolean flag",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		analyzer.Flags.Bool("limit", false, "not an integer")
		return analyzer
	}
	options := adapterOptions("kind-mismatch-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{Name: "limit", Summary: "set a limit", Kind: rules.OptionInteger, Required: true},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "limit", Analyzer: "kindmismatch", Flag: "limit"},
	}
	if _, err := analysis.AdaptAnalyzerFactory(factory, options);
		err == nil || !strings.Contains(err.Error(), "flag kind boolean; want integer") {
		t.Fatalf("AdaptAnalyzerFactory() flag kind error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryRejectsAliasedFlagStorage(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{
			Name: "aliasedflags",
			Doc: "shares flag storage",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		var shared bool
		analyzer.Flags.BoolVar(&shared, "first", false, "first option")
		analyzer.Flags.BoolVar(&shared, "second", false, "second option")
		return analyzer
	}
	options := adapterOptions("aliased-flags-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{Name: "first", Summary: "first option", Kind: rules.OptionBoolean, Required: true},
		{
			Name: "second",
			Summary: "second option",
			Kind: rules.OptionBoolean,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "first", Analyzer: "aliasedflags", Flag: "first"},
		{Option: "second", Analyzer: "aliasedflags", Flag: "second"},
	}
	if _, err := analysis.AdaptAnalyzerFactory(factory, options);
		err == nil || !strings.Contains(err.Error(), "share value storage") {
		t.Fatalf("AdaptAnalyzerFactory() aliased flag error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryContainsFlagGetterPanics(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{
			Name: "panickingflag",
			Doc: "has a panicking flag getter",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		analyzer.Flags.Var(&panickingAdapterFlag{}, "value", "panics while inspected")
		return analyzer
	}
	options := adapterOptions("panicking-flag-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{Name: "value", Summary: "flag value", Kind: rules.OptionString, Required: true},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "value", Analyzer: "panickingflag", Flag: "value"},
	}
	if _, err := analysis.AdaptAnalyzerFactory(factory, options);
		err == nil ||
			!strings.Contains(err.Error(), "flag getter panicked: getter failed") {
		t.Fatalf("AdaptAnalyzerFactory() flag getter panic error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryContainsFlagSetPanics(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{
			Name: "panicsetflag",
			Doc: "has a panicking flag setter",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		analyzer.Flags.Var(&panickingSetAdapterFlag{}, "value", "panics while bound")
		return analyzer
	}
	options := adapterOptions("panicking-set-flag-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{Name: "value", Summary: "flag value", Kind: rules.OptionString, Required: true},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "value", Analyzer: "panicsetflag", Flag: "value"},
	}
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("panicset.go", []byte("package panicset\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			RuleOptions: map[string]rules.OptionSet{
				"panicking-set-flag-analyzer": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"value": rules.StringOption("configured"),
					},
				),
			},
		},
	)
	if err == nil || !strings.Contains(err.Error(), "flag setter panicked: set failed") {
		t.Fatalf("Run() flag setter panic error = %v", err)
	}
}

func TestAdaptAnalyzerFactoryRejectsInvalidFlagBindings(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{
			Name: "bindingvalidation",
			Doc: "validates bindings",
			Run: func(*goanalysis.Pass) (any, error) {
				return nil, nil
			},
		}
		analyzer.Flags.Bool("enabled", false, "enable reporting")
		analyzer.Flags.Bool("other", false, "another flag")
		return analyzer
	}
	base := func() analysis.AnalyzerAdapterOptions {
		options := adapterOptions("binding-validation-analyzer")
		options.Metadata.Options = []rules.OptionMetadata{
			{
				Name: "enabled",
				Summary: "enable reporting",
				Kind: rules.OptionBoolean,
				Required: true,
			},
			{
				Name: "alternate",
				Summary: "alternate behavior",
				Kind: rules.OptionBoolean,
				Required: true,
			},
		}
		options.FlagBindings = []analysis.AnalyzerFlagBinding{
			{Option: "enabled", Analyzer: "bindingvalidation", Flag: "enabled"},
			{Option: "alternate", Analyzer: "bindingvalidation", Flag: "other"},
		}
		return options
	}
	tests := []struct {
		name string
		mutate func(*analysis.AnalyzerAdapterOptions)
		wantError string
	}{
		{
			name: "incomplete",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.FlagBindings[0].Flag = ""
			},
			wantError: "flag binding 0 is incomplete",
		},
		{
			name: "unknown option",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.FlagBindings[0].Option = "missing"
			},
			wantError: "unknown option \"missing\"",
		},
		{
			name: "unknown analyzer",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.FlagBindings[0].Analyzer = "missing"
			},
			wantError: "unknown analyzer \"missing\"",
		},
		{
			name: "unknown flag",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.FlagBindings[0].Flag = "missing"
			},
			wantError: "has no flag \"missing\"",
		},
		{
			name: "duplicate option",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.FlagBindings[1].Option = "enabled"
			},
			wantError: "option \"enabled\" is bound more than once",
		},
		{
			name: "duplicate flag",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.FlagBindings[1].Flag = "enabled"
			},
			wantError: "flag \"bindingvalidation\".enabled is bound more than once",
		},
		{
			name: "unbound option",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.FlagBindings = options.FlagBindings[:1]
			},
			wantError: "native option \"alternate\" has no analyzer flag binding",
		},
		{
			name: "unbound flag",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.Metadata.Options = options.Metadata.Options[:1]
				options.FlagBindings = options.FlagBindings[:1]
			},
			wantError: "flag \"bindingvalidation\".other has no native option binding",
		},
		{
			name: "string list",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.Metadata.Options[0].Kind = rules.OptionStrings
			},
			wantError: "string-list option \"enabled\" cannot bind",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				options := base()
				test.mutate(&options)
				if _, err := analysis.AdaptAnalyzerFactory(factory, options);
					err == nil ||
						!strings.Contains(err.Error(), test.wantError) {
					t.Fatalf(
						"AdaptAnalyzerFactory() error = %v, want %q",
						err,
						test.wantError,
					)
				}
			},
		)
	}
}

func TestAdaptAnalyzerFactoryBindsTypedOptionsToFreshPackageFlags(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{Name: "configuredpkg", Doc: "reports when enabled"}
		enabled := analyzer.Flags.Bool("enabled", false, "enable reporting")
		analyzer.Run = func(pass *goanalysis.Pass) (any, error) {
			if *enabled {
				pass.Reportf(pass.Files[0].Name.Pos(), "enabled")
			}
			return nil, nil
		}
		return analyzer
	}
	options := adapterOptions("configured-package-analyzer")
	options.Metadata.Requirement = rules.RequireTypes
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "configuredpkg", Flag: "enabled"},
	}
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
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
		"module example.com/configuredpkg\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "configured.go"), "package configuredpkg\n")
	run := func(enabled bool) analysis.PackageResult {
		t.Helper()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				RuleOptions: map[string]rules.OptionSet{
					"configured-package-analyzer": rules.NewOptionSet(
						map[string]rules.OptionValue{
							"enabled": rules.BooleanOption(enabled),
						},
					),
				},
			},
			analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}},
		)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if enabled := run(true); len(enabled.Files) != 1 || len(enabled.Files[0].Diagnostics) != 1 {
		t.Fatalf("enabled package result = %#v", enabled)
	}
	if disabled := run(false);
		len(disabled.Files) != 1 || len(disabled.Files[0].Diagnostics) != 0 {
		t.Fatalf("disabled package result = %#v", disabled)
	}
}

func TestAdaptAnalyzerFactoryBindsPrerequisiteFlagsInOnePackageGraph(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		prerequisite := &goanalysis.Analyzer{
			Name: "configuredprerequisite",
			Doc: "returns whether reporting is enabled",
			ResultType: reflect.TypeFor[bool](),
		}
		enabled := prerequisite.Flags.Bool("enabled", false, "enable reporting")
		prerequisite.Run = func(*goanalysis.Pass) (any, error) {
			return *enabled, nil
		}
		root := &goanalysis.Analyzer{
			Name: "configuredroot",
			Doc: "reports prerequisite configuration",
			Requires: []*goanalysis.Analyzer{prerequisite},
		}
		message := root.Flags.String("message", "default", "diagnostic message")
		root.Run = func(pass *goanalysis.Pass) (any, error) {
			if pass.ResultOf[prerequisite].(bool) {
				pass.Report(
					goanalysis.Diagnostic{
						Pos: pass.Files[0].Name.Pos(),
						Message: *message,
					},
				)
			}
			return nil, nil
		}
		return root
	}
	options := adapterOptions("configured-prerequisite-analyzer")
	options.Metadata.Requirement = rules.RequireTypes
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Required: true,
		},
		{
			Name: "message",
			Summary: "diagnostic message",
			Kind: rules.OptionString,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "configuredprerequisite", Flag: "enabled"},
		{Option: "message", Analyzer: "configuredroot", Flag: "message"},
	}
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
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
		"module example.com/configuredgraph\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "configured.go"), "package configuredgraph\n")
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			RuleOptions: map[string]rules.OptionSet{
				"configured-prerequisite-analyzer": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"enabled": rules.BooleanOption(true),
						"message": rules.StringOption("configured message"),
					},
				),
			},
		},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Message != "configured message" {
		t.Fatalf("configured prerequisite result = %#v", result)
	}
}

func TestAdaptAnalyzerFactorySnapshotsOptionDefaults(t *testing.T) {
	t.Parallel()

	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{Name: "defaulted", Doc: "reports when enabled"}
		enabled := analyzer.Flags.Bool("enabled", false, "enable reporting")
		analyzer.Run = func(pass *goanalysis.Pass) (any, error) {
			if *enabled {
				pass.Reportf(pass.Files[0].Name.Pos(), "enabled")
			}
			return nil, nil
		}
		return analyzer
	}
	defaultValue := rules.BooleanOption(false)
	options := adapterOptions("defaulted-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "enabled",
			Summary: "enable reporting",
			Kind: rules.OptionBoolean,
			Default: &defaultValue,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "enabled", Analyzer: "defaulted", Flag: "enabled"},
	}
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
	if err != nil {
		t.Fatal(err)
	}
	defaultValue = rules.BooleanOption(true)
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("defaulted.go", []byte("package defaulted\n"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 0 {
		t.Fatalf("defaulted diagnostics = %#v", result.Diagnostics)
	}
}

func TestAdaptAnalyzerFactoryIsolatesConcurrentSyntaxFlags(t *testing.T) {
	t.Parallel()

	entered := make(chan string, 2)
	release := make(chan struct{})
	factory := func() *goanalysis.Analyzer {
		analyzer := &goanalysis.Analyzer{Name: "concurrentflags", Doc: "isolates flags"}
		mode := analyzer.Flags.String("mode", "quiet", "select reporting mode")
		analyzer.Run = func(pass *goanalysis.Pass) (any, error) {
			entered <- *mode
			<-release
			if *mode == "report" {
				pass.Reportf(pass.Files[0].Name.Pos(), "reported")
			}
			return nil, nil
		}
		return analyzer
	}
	options := adapterOptions("concurrent-flags-analyzer")
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "mode",
			Summary: "select reporting mode",
			Kind: rules.OptionString,
			Required: true,
		},
	}
	options.FlagBindings = []analysis.AnalyzerFlagBinding{
		{Option: "mode", Analyzer: "concurrentflags", Flag: "mode"},
	}
	adapted, err := analysis.AdaptAnalyzerFactory(factory, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("concurrent.go", []byte("package concurrent\n"))
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		mode string
		result analysis.Result
		err error
	}
	outcomes := make(chan outcome, 2)
	for _, mode := range []string{"report", "quiet"} {
		go func() {
			result, err := analysis.Run(
				context.Background(),
				file,
				registry,
				analysis.RunOptions{
					Preset: rules.PresetCorrectness,
					RuleOptions: map[string]rules.OptionSet{
						"concurrent-flags-analyzer": rules.NewOptionSet(
							map[string]rules.OptionValue{
								"mode": rules.StringOption(mode),
							},
						),
					},
				},
			)
			outcomes <- outcome{mode: mode, result: result, err: err}
		}()
	}
	seen := map[string]bool{}
	for range 2 {
		select {
		case mode := <-entered:
			seen[mode] = true
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("concurrent analyzer runs did not both enter")
		}
	}
	close(release)
	if !seen["report"] || !seen["quiet"] {
		t.Fatalf("concurrent flag values = %#v", seen)
	}
	for range 2 {
		got := <-outcomes
		if got.err != nil {
			t.Fatal(got.err)
		}
		wantDiagnostics := 0
		if got.mode == "report" {
			wantDiagnostics = 1
		}
		if len(got.result.Diagnostics) != wantDiagnostics {
			t.Fatalf("%s diagnostics = %#v", got.mode, got.result.Diagnostics)
		}
	}
}

func TestAdaptAnalyzerRunsTypedPackagesOncePerOwnedSource(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	testPath := filepath.Join(root, "adapter_test.go")
	input := `package adapter

import "testing"

func Testwrong(t *testing.T) {}
`
	writeTypesFixture(t, testPath, input)

	options := adapterOptions("test-name")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(testsanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := make([]rules.Diagnostic, 0)
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	if len(result.LoadDiagnostics) != 0 ||
		len(result.SourceProblems) != 0 ||
		len(diagnostics) != 1 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	diagnostic := diagnostics[0]
	start := strings.Index(input, "Testwrong")
	if diagnostic.RuleID != "test-name" ||
		diagnostic.Path != testPath ||
		diagnostic.Range != (source.Range{Start: start, End: start + len("Testwrong")}) ||
		!strings.Contains(diagnostic.Message, "Testwrong has malformed name") {
		t.Fatalf("typed adapter diagnostic = %#v", diagnostic)
	}
}

func TestAdaptAnalyzerRunsTypedPrerequisiteAnalyzers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "adapter.go")
	input := `package adapter

import "sync/atomic"

func increment(value *uint64) {
	*value = atomic.AddUint64(value, 1)
}
`
	writeTypesFixture(t, path, input)
	options := adapterOptions("atomic-assignment")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(atomicanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	start := strings.Index(input, "*value =")
	if diagnostic.RuleID != "atomic-assignment" ||
		diagnostic.Path != path ||
		diagnostic.Range.Start != start ||
		!strings.Contains(diagnostic.Message, "direct assignment to atomic value") {
		t.Fatalf("atomic diagnostic = %#v", diagnostic)
	}
}

func TestAdaptAnalyzerStopsAfterCanceledTypedPrerequisite(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	ctx, cancel := context.WithCancel(context.Background())
	prerequisite := &goanalysis.Analyzer{
		Name: "cancelingprerequisite",
		Doc: "cancels prerequisite execution",
		ResultType: reflect.TypeFor[string](),
		Run: func(*goanalysis.Pass) (any, error) {
			cancel()
			return "ready", nil
		},
	}
	rootRan := false
	upstream := &goanalysis.Analyzer{
		Name: "aftercancellation",
		Doc: "must not run after cancellation",
		Requires: []*goanalysis.Analyzer{prerequisite},
		Run: func(*goanalysis.Pass) (any, error) {
			rootRan = true
			return nil, nil
		},
	}
	options := adapterOptions("prerequisite-cancellation")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		ctx,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if !errors.Is(err, context.Canceled) || rootRan {
		t.Fatalf("RunPackages() error = %v, root ran = %t", err, rootRan)
	}
}

func TestAdaptAnalyzerRunsSharedTypedPrerequisiteDAGOnce(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	leafRuns := 0
	leaf := &goanalysis.Analyzer{
		Name: "leafresult",
		Doc: "provides a shared result",
		ResultType: reflect.TypeFor[string](),
		Run: func(*goanalysis.Pass) (any, error) {
			leafRuns++
			return "shared", nil
		},
	}
	newBranch := func(name string) *goanalysis.Analyzer {
		return &goanalysis.Analyzer{
			Name: name,
			Doc: "consumes the shared result",
			Requires: []*goanalysis.Analyzer{leaf},
			ResultType: reflect.TypeFor[int](),
			Run: func(pass *goanalysis.Pass) (any, error) {
				if pass.ResultOf[leaf] != "shared" {
					return nil, errors.New(
						"branch omitted shared prerequisite result",
					)
				}
				return len(name), nil
			},
		}
	}
	left := newBranch("leftbranch")
	right := newBranch("rightbranch")
	upstream := &goanalysis.Analyzer{
		Name: "dagroot",
		Doc: "consumes both branches",
		Requires: []*goanalysis.Analyzer{right, left},
		ResultType: reflect.TypeFor[string](),
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.ResultOf[left] != len(left.Name) ||
				pass.ResultOf[right] != len(right.Name) ||
				len(pass.ResultOf) != 2 {
				return nil, errors.New("root omitted direct prerequisite results")
			}
			pass.ReportRangef(pass.Files[0].Name, "prerequisite DAG")
			return "complete", nil
		},
	}
	options := adapterOptions("prerequisite-dag")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if leafRuns != 1 || len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("prerequisite DAG runs = %d, result = %#v", leafRuns, result)
	}
}

func TestAdaptAnalyzerRunsPackageFactsAcrossDependencies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nconst _greeting_ = \"hello\"\n",
	)
	path := filepath.Join(root, "adapter.go")
	input := `package adapter

import _ "example.com/adapter/dep"

const _audience_ = "world"
`
	writeTypesFixture(t, path, input)
	options := adapterOptions("package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	statistics := analysis.NewStatistics()
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness, Statistics: statistics},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	if paths := result.Sources.Paths(); !reflect.DeepEqual(paths, []string{path}) {
		t.Fatalf("retained reporter sources = %q, want only %q", paths, path)
	}
	if loads := statistics.Snapshot().PackageLoads.Calls; loads != 4 {
		t.Fatalf(
			"package loads = %d, want initial, wave metadata, dependency wave, and reporter reload",
			loads,
		)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	importSpec := `_ "example.com/adapter/dep"`
	start := strings.Index(input, importSpec)
	if diagnostic.RuleID != "package-facts" ||
		diagnostic.Path != path ||
		diagnostic.Range != (source.Range{Start: start, End: start + len(importSpec)}) ||
		diagnostic.Message != "greeting=\"hello\"" {
		t.Fatalf("package fact diagnostic = %#v", diagnostic)
	}
}

func TestAdaptAnalyzerDependencyFactFilterSkipsImpossibleExporters(t *testing.T) {
	tests := []struct {
		name string
		dependency string
		wantDependencyRuns int
		wantDiagnostics int
		wantPackageLoads uint64
	}{
		{
			name: "no variadic declaration",
			dependency: "package dep\nconst Value = 1\n",
			// The main load, the schedule's go list graph, the candidate
			// metadata and the root reload; no dependency wave.
			wantPackageLoads: 4,
		},
		{
			name: "variadic declaration",
			dependency: "package dep\nfunc Wrap(values ...any) {}\n",
			wantDependencyRuns: 1,
			wantDiagnostics: 1,
			wantPackageLoads: 5,
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				root := t.TempDir()
				writeTypesFixture(
					t,
					filepath.Join(root, "go.mod"),
					"module example.com/adapter\n\ngo 1.26.0\n",
				)
				dependencyPath := filepath.Join(root, "dep", "dep.go")
				writeTypesFixture(t, dependencyPath, test.dependency)
				rootPath := filepath.Join(root, "adapter.go")
				writeTypesFixture(
					t,
					rootPath,
					"package adapter\nimport _ \"example.com/adapter/dep\"\n",
				)
				dependencyRuns := 0
				analyzer := &goanalysis.Analyzer{
					Name: "filteredfacts",
					Doc: "exports facts only from variadic declarations",
					Run: func(pass *goanalysis.Pass) (any, error) {
						if pass.Pkg.Path() == "example.com/adapter/dep" {
							dependencyRuns++
							input, err := pass.ReadFile(dependencyPath)
							if err != nil {
								return nil, err
							}
							if bytes.Contains(input, []byte("...")) {
								pass.ExportPackageFact(
									&packageScopeFact{
										Value: "candidate",
									},
								)
							}
							return nil, nil
						}
						for _, imported := range pass.Pkg.Imports() {
							fact := new(packageScopeFact)
							if imported.Path() ==
								"example.com/adapter/dep" &&
								pass.ImportPackageFact(
									imported,
									fact,
								) {
								pass.ReportRangef(
									pass.Files[0].Name,
									"%s",
									fact.Value,
								)
							}
						}
						return nil, nil
					},
					FactTypes: []goanalysis.Fact{new(packageScopeFact)},
				}
				options := adapterOptions("filtered-package-facts")
				options.Metadata.Requirement = rules.RequireTypes
				options.ReadOnlyAudited = true
				options.DependencyFactFilter = &analysis.AnalyzerDependencyFactFilter{
					Identity: "variadic-source-v1",
					PackageMayExport: func(
						sources []analysis.AnalyzerDependencyFactSource,
					) (bool, error) {
						for _, source := range sources {
							if bytes.Contains(
								source.Bytes,
								[]byte("..."),
							) {
								return true, nil
							}
						}
						return false, nil
					},
					Audited: true,
				}
				adapted, err := analysis.AdaptAnalyzer(analyzer, options)
				if err != nil {
					t.Fatal(err)
				}
				registry, err := rules.NewRegistry(adapted)
				if err != nil {
					t.Fatal(err)
				}
				statistics := analysis.NewStatistics()
				result, err := analysis.RunPackages(
					context.Background(),
					registry,
					analysis.RunOptions{
						Preset: rules.PresetCorrectness,
						Statistics: statistics,
					},
					analysis.PackageLoadOptions{
						Dir: root,
						Patterns: []string{"."},
						ModuleMode: analysis.ModuleReadonly,
					},
				)
				if err != nil {
					t.Fatal(err)
				}
				if dependencyRuns != test.wantDependencyRuns ||
					len(result.Files) != 1 ||
					result.Files[0].Path != rootPath ||
					len(result.Files[0].Diagnostics) != test.wantDiagnostics {
					t.Fatalf(
						"dependency runs = %d, result = %#v",
						dependencyRuns,
						result,
					)
				}
				if loads := statistics.Snapshot().PackageLoads.Calls;
					loads != test.wantPackageLoads {
					t.Fatalf(
						"package loads = %d, want %d",
						loads,
						test.wantPackageLoads,
					)
				}
			},
		)
	}
}

func TestAdaptAnalyzerUsesAuditedExternalFactRunner(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "adapter.go")
	input := "package adapter\n\nfunc run() {}\n"
	writeTypesFixture(t, path, input)
	start := strings.Index(input, "run")
	analyzer := &goanalysis.Analyzer{
		Name: "externalfacts",
		Doc: "runs through an exact external fact driver",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, errors.New("in-process fact analyzer executed")
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("external-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.ExternalFactExecution = &analysis.AnalyzerExternalFactExecution{
		Identity: "externalfacts-v1",
		Analyzer: "externalfacts",
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	runner := packageFactAnalyzerRunnerFunc(
		func(
			ctx context.Context,
			request analysis.PackageFactAnalyzerRequest,
		) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if request.Identity != "externalfacts-v1" ||
				request.Analyzer != "externalfacts" ||
				request.LoadOptions.Dir != root {
				t.Fatalf("external request = %#v", request)
			}
			return []analysis.PackageFactAnalyzerDiagnostic{
				{
					Analyzer: "externalfacts",
					Path: path,
					Range: source.Range{Start: start, End: start + len("run")},
					Message: "external fact diagnostic",
				},
			}, nil
		},
	)
	ctx := analysis.WithPackageFactAnalyzerRunner(context.Background(), runner)
	result, err := analysis.RunPackages(
		ctx,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].RuleID != "external-package-facts" ||
		result.Files[0].Diagnostics[0].Range !=
			(source.Range{Start: start, End: start + len("run")}) ||
		result.Files[0].Diagnostics[0].Message != "external fact diagnostic" {
		t.Fatalf("RunPackages() = %#v", result)
	}
}

func TestAdaptAnalyzerSkipsExternalFactRunnerWithoutSources(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/empty\n\ngo 1.26.0\n",
	)
	analyzer := &goanalysis.Analyzer{
		Name: "externalfacts",
		Doc: "runs through an exact external fact driver",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, errors.New("in-process fact analyzer executed")
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("external-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.ExternalFactExecution = &analysis.AnalyzerExternalFactExecution{
		Identity: "externalfacts-v1",
		Analyzer: "externalfacts",
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	// go vet fails with "no packages to vet" when a module has no Go
	// packages, so the external runner must not run at all.
	runner := packageFactAnalyzerRunnerFunc(
		func(
			context.Context,
			analysis.PackageFactAnalyzerRequest,
		) ([]analysis.PackageFactAnalyzerDiagnostic, error) {
			return nil, errors.New("no packages to vet")
		},
	)
	ctx := analysis.WithPackageFactAnalyzerRunner(context.Background(), runner)
	result, err := analysis.RunPackages(
		ctx,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil || len(result.Files) != 0 {
		t.Fatalf("RunPackages(empty module) = %#v, %v", result, err)
	}
}

func TestAdaptAnalyzerFactWavesHonorRetainedSourceByteLimit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	dependencyInput := "package dep\nconst Value = 1\n"
	writeTypesFixture(t, filepath.Join(root, "dep", "dep.go"), dependencyInput)
	rootInput := "package adapter\nimport _ \"example.com/adapter/dep\"\n"
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), rootInput)
	analyzer := &goanalysis.Analyzer{
		Name: "boundedfacts",
		Doc: "exports facts within the configured source budget",
		Run: func(pass *goanalysis.Pass) (any, error) {
			pass.ExportPackageFact(new(adapterFact))
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("bounded-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	maximum := int64(len(rootInput) + len(dependencyInput) - 1)
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			MaxSourceBytes: maximum,
		},
	)
	remaining := int64(len(dependencyInput) - 1)
	if err == nil ||
		!strings.Contains(err.Error(), "after retained roots") ||
		!strings.Contains(
			err.Error(),
			fmt.Sprintf("typed source set exceeds %d-byte limit", remaining),
		) {
		t.Fatalf("RunPackages() error = %v, want combined source-byte refusal", err)
	}
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			MaxSourceFiles: 1,
		},
	)
	if err == nil ||
		!strings.Contains(err.Error(), "after retained roots") ||
		!strings.Contains(err.Error(), "package fact source set exceeds 1-file limit") {
		t.Fatalf("RunPackages() error = %v, want combined source-file refusal", err)
	}
}

func TestAdaptAnalyzerFactWavesHonorDependencyOverlays(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	dependencyPath := filepath.Join(root, "dep", "dep.go")
	writeTypesFixture(t, dependencyPath, "package dep\nconst Value = \"disk\"\n")
	rootPath := filepath.Join(root, "adapter.go")
	writeTypesFixture(t, rootPath, "package adapter\nimport _ \"example.com/adapter/dep\"\n")
	overlay := []byte("package dep\nconst Value = \"overlay\"\n")
	analyzer := &goanalysis.Analyzer{
		Name: "overlayfacts",
		Doc: "reports facts produced from dependency overlays",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.Pkg.Path() == "example.com/adapter/dep" {
				input, err := pass.ReadFile(
					pass.Fset.Position(pass.Files[0].Pos()).Filename,
				)
				if err != nil {
					return nil, err
				}
				value := "disk"
				if bytes.Contains(input, []byte(`"overlay"`)) {
					value = "overlay"
				}
				pass.ExportPackageFact(&packageScopeFact{Value: value})
				return nil, nil
			}
			for _, imported := range pass.Pkg.Imports() {
				if imported.Path() != "example.com/adapter/dep" {
					continue
				}
				fact := new(packageScopeFact)
				if pass.ImportPackageFact(imported, fact) {
					pass.ReportRangef(pass.Files[0].Name, "%s", fact.Value)
				}
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("overlay-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Overlay: map[string][]byte{dependencyPath: overlay},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		result.Files[0].Path != rootPath ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Message != "overlay" {
		t.Fatalf("RunPackages() = %#v", result)
	}
}

func TestAdaptAnalyzerFactSnapshotsPreserveTestVariants(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter_test.go"),
		"package adapter\nimport \"testing\"\nfunc TestInternal(t *testing.T) {}\n",
	)
	externalPath := filepath.Join(root, "external_test.go")
	writeTypesFixture(
		t,
		externalPath,
		"package adapter_test\nimport (\n\t_ \"example.com/adapter\"\n\t\"testing\"\n)\nfunc TestExternal(t *testing.T) {}\n",
	)
	analyzer := &goanalysis.Analyzer{
		Name: "variantfacts",
		Doc: "reports facts from the exact imported test variant",
		Run: func(pass *goanalysis.Pass) (any, error) {
			switch pass.Pkg.Path() {
			case "example.com/adapter":
				value := "base"
				if pass.Pkg.Scope().Lookup("TestInternal") != nil {
					value = "augmented"
				}
				pass.ExportPackageFact(&packageScopeFact{Value: value})
			case "example.com/adapter_test":
				for _, imported := range pass.Pkg.Imports() {
					if imported.Path() != "example.com/adapter" {
						continue
					}
					fact := new(packageScopeFact)
					if pass.ImportPackageFact(imported, fact) {
						pass.ReportRangef(
							pass.Files[0].Name,
							"%s",
							fact.Value,
						)
					}
				}
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("variant-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics := make([]rules.Diagnostic, 0)
	for _, file := range result.Files {
		diagnostics = append(diagnostics, file.Diagnostics...)
	}
	if len(diagnostics) != 1 ||
		diagnostics[0].Path != externalPath ||
		diagnostics[0].Message != "augmented" {
		t.Fatalf("RunPackages() diagnostics = %#v", diagnostics)
	}
}

func TestAdaptAnalyzerCachesPackageFactsAcrossIndependentLoads(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	dependencyPath := filepath.Join(root, "dep", "dep.go")
	writeTypesFixture(t, dependencyPath, "package dep\nconst _greeting_ = \"hello\"\n")
	path := filepath.Join(root, "adapter.go")
	writeTypesFixture(
		t,
		path,
		"package adapter\nimport _ \"example.com/adapter/dep\"\nconst _audience_ = \"world\"\n",
	)
	// Sources written just before a run are too recent to key the cache by.
	backdate(t, root)

	upstream := *pkgfactanalyzer.Analyzer
	runs := 0
	run := upstream.Run
	upstream.Run = func(pass *goanalysis.Pass) (any, error) {
		runs++
		return run(pass)
	}
	options := adapterOptions("cached-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(&upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "cache")
	store, err := cache.Open(cacheRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	runOptions := analysis.RunOptions{
		Preset: rules.PresetCorrectness,
		Cache: packageAnalyzerCacheOptions(store),
	}
	loadOptions := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
		Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH,
	}
	first, err := analysis.RunPackages(context.Background(), registry, runOptions, loadOptions)
	if err != nil {
		t.Fatal(err)
	}
	coldRuns := runs
	if coldRuns < 2 ||
		len(first.Files) != 1 ||
		len(first.Files[0].Diagnostics) != 1 ||
		first.Files[0].Diagnostics[0].Message != `greeting="hello"` {
		t.Fatalf("cold RunPackages() runs = %d, result = %#v", coldRuns, first)
	}
	second, err := analysis.RunPackages(context.Background(), registry, runOptions, loadOptions)
	if err != nil {
		t.Fatal(err)
	}
	if runs != coldRuns || !reflect.DeepEqual(second.Files, first.Files) {
		t.Fatalf(
			"warm RunPackages() runs = %d, want %d; result = %#v",
			runs,
			coldRuns,
			second,
		)
	}
	corruptPackageAnalyzerCache(t, cacheRoot)
	recovered, err := analysis.RunPackages(
		context.Background(),
		registry,
		runOptions,
		loadOptions,
	)
	if err != nil {
		t.Fatal(err)
	}
	recoveredRuns := runs
	if recoveredRuns <= coldRuns || !reflect.DeepEqual(recovered.Files, first.Files) {
		t.Fatalf(
			"recovered RunPackages() runs = %d, result = %#v",
			recoveredRuns,
			recovered,
		)
	}
	if _, err := analysis.RunPackages(context.Background(), registry, runOptions, loadOptions);
		err != nil {
		t.Fatal(err)
	}
	if runs != recoveredRuns {
		t.Fatalf("repaired warm RunPackages() runs = %d, want %d", runs, recoveredRuns)
	}

	writeTypesFixture(t, dependencyPath, "package dep\nconst _greeting_ = \"changed\"\n")
	third, err := analysis.RunPackages(context.Background(), registry, runOptions, loadOptions)
	if err != nil {
		t.Fatal(err)
	}
	if runs <= recoveredRuns ||
		len(third.Files) != 1 ||
		len(third.Files[0].Diagnostics) != 1 ||
		third.Files[0].Diagnostics[0].Message != `greeting="changed"` {
		t.Fatalf("invalidated RunPackages() runs = %d, result = %#v", runs, third)
	}
}

func TestAdaptAnalyzerRestoresDependencyFactsWithoutLoadingThem(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	leafPath := filepath.Join(root, "leaf", "leaf.go")
	writeTypesFixture(t, leafPath, "package leaf\ntype T int\nconst _greeting_ = \"hello\"\n")
	writeTypesFixture(
		t,
		filepath.Join(root, "mid", "mid.go"),
		"package mid\nimport \"example.com/adapter/leaf\"\nvar V leaf.T\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/mid\"\n",
	)
	ageFactCacheFixture(t, root)
	options := adapterOptions("restored-dependency-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	cacheRoot := filepath.Join(t.TempDir(), "cache")
	store, err := cache.Open(cacheRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	var last analysis.StatisticsSnapshot
	run := func() (string, uint64) {
		t.Helper()
		statistics := analysis.NewStatistics()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
				Statistics: statistics,
			},
			packageAnalyzerCacheLoadOptions(root),
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
			t.Fatalf("RunPackages() = %#v", result)
		}
		last = statistics.Snapshot()
		return result.Files[0].Diagnostics[0].Message, last.PackageLoads.Calls
	}
	message, coldLoads := run()
	if message != `greeting="hello"` {
		t.Fatalf("cold message = %q", message)
	}
	// The warm run restores both dependencies' facts from the cache, so it
	// skips the dependency wave the cold run loaded.
	message, warmLoads := run()
	if message != `greeting="hello"` || warmLoads != coldLoads - 1 {
		t.Fatalf(
			"warm message = %q, package loads = %d, want %d",
			message,
			warmLoads,
			coldLoads - 1,
		)
	}
	// Deleting any one entry costs at most a wave and changes no finding.
	var entries []string
	if err := filepath.WalkDir(
		cacheRoot,
		func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				entries = append(entries, path)
			}
			return err
		},
	);
		err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if err := os.Remove(entry); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		if message, loads := run(); message != `greeting="hello"` || loads > coldLoads {
			t.Fatalf(
				"after deleting %s message = %q, package loads = %d",
				entry,
				message,
				loads,
			)
		}
	}
	// An edit to mid alone recomputes mid on top of leaf's restored facts.
	writeTypesFixture(
		t,
		filepath.Join(root, "mid", "mid.go"),
		"package mid\nimport \"example.com/adapter/leaf\"\nvar V leaf.T\nvar W = 1\n",
	)
	ageFactCacheFixture(t, root)
	for _, want := range []uint64{coldLoads, coldLoads - 1} {
		if message, loads := run(); message != `greeting="hello"` || loads != want {
			t.Fatalf(
				"after mid edit message = %q, package loads = %d, want %d",
				message,
				loads,
				want,
			)
		}
		// The first run restores leaf and recomputes mid and the root.
		if want == coldLoads && (last.Cache.Hits != 1 || last.Cache.Misses != 2) {
			t.Fatalf(
				"after mid edit cache = %+v, want leaf's hit and two misses",
				last.Cache,
			)
		}
	}
	// A corrupt cache costs one cold run and changes no finding.
	corruptPackageAnalyzerCache(t, cacheRoot)
	for _, want := range []uint64{coldLoads, coldLoads - 1} {
		message, loads := run()
		if message != `greeting="hello"` || loads != want {
			t.Fatalf(
				"after corruption message = %q, package loads = %d, want %d",
				message,
				loads,
				want,
			)
		}
	}
	// A go.mod change invalidates every dependency's facts, which are then
	// cached again under the new key. The edits are backdated, so the keys
	// and not the recent-edit rule decide.
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n\n// changed\n",
	)
	ageFactCacheFixture(t, root)
	for _, want := range []uint64{coldLoads, coldLoads - 1} {
		if message, loads := run(); message != `greeting="hello"` || loads != want {
			t.Fatalf(
				"after go.mod change message = %q, package loads = %d, want %d",
				message,
				loads,
				want,
			)
		}
	}
	// An edit to a dependency's own import invalidates the dependency too.
	writeTypesFixture(t, leafPath, "package leaf\ntype T int\nconst _greeting_ = \"changed\"\n")
	ageFactCacheFixture(t, root)
	for _, want := range []uint64{coldLoads, coldLoads - 1} {
		if message, loads := run(); message != `greeting="changed"` || loads != want {
			t.Fatalf(
				"edited message = %q, package loads = %d, want %d",
				message,
				loads,
				want,
			)
		}
	}
}

func TestAdaptAnalyzerDoesNotCacheDependencyFactsEditedDuringTheRun(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	leafPath := filepath.Join(root, "leaf", "leaf.go")
	writeTypesFixture(t, leafPath, "package leaf\ntype T int\nconst _greeting_ = \"hello\"\n")
	writeTypesFixture(
		t,
		filepath.Join(root, "mid", "mid.go"),
		"package mid\nimport \"example.com/adapter/leaf\"\nvar V leaf.T\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/mid\"\n",
	)
	ageFactCacheFixture(t, root)
	// While analyzing leaf, the first run touches leaf's source, as an
	// editor save during the run would.
	touch := true
	upstream := *pkgfactanalyzer.Analyzer
	run := upstream.Run
	upstream.Run = func(pass *goanalysis.Pass) (any, error) {
		if touch && pass.Pkg.Path() == "example.com/adapter/leaf" {
			edited := time.Now().Add(-30 * time.Minute)
			if err := os.Chtimes(leafPath, edited, edited); err != nil {
				return nil, err
			}
		}
		return run(pass)
	}
	options := adapterOptions("dependency-facts-edited-during-run")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(&upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	runWith := func(store *cache.Store) analysis.StatisticsSnapshot {
		t.Helper()
		statistics := analysis.NewStatistics()
		if _, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
				Statistics: statistics,
			},
			packageAnalyzerCacheLoadOptions(root),
		);
			err != nil {
			t.Fatal(err)
		}
		return statistics.Snapshot()
	}
	loads := func() uint64 {
		t.Helper()
		return runWith(store).PackageLoads.Calls
	}
	touched := runWith(store)
	cold := touched.PackageLoads.Calls
	touch = false
	// The touched run writes nothing: leaf, mid, which imports it, and the
	// root, keyed by mid's facts, all stay uncached. An untouched cold run
	// with its own store writes all three.
	other, err := cache.Open(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := other.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	if untouched := runWith(other); touched.Cache.Writes != 0 || untouched.Cache.Writes != 3 {
		t.Fatalf(
			"cache writes untouched = %d, touched = %d; want 3 and 0",
			untouched.Cache.Writes,
			touched.Cache.Writes,
		)
	}
	// Neither leaf nor mid, which imports it, may have been stored: the
	// next run computes both again.
	if warm := loads(); warm != cold {
		t.Fatalf("package loads after an edit during the run = %d, want %d", warm, cold)
	}
	if warm := loads(); warm != cold - 1 {
		t.Fatalf("package loads on the following run = %d, want %d", warm, cold - 1)
	}
}

func TestAdaptAnalyzerDoesNotCacheDependencyFactsMissingARootsFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "leaf", "leaf.go"),
		"package leaf\ntype T int\nconst _greeting_ = \"hello\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "mid", "mid.go"),
		"package mid\nimport \"example.com/adapter/leaf\"\nvar V leaf.T\n",
	)
	adapterPath := filepath.Join(root, "adapter.go")
	writeTypesFixture(t, adapterPath, "package adapter\nimport _ \"example.com/adapter/mid\"\n")
	ageFactCacheFixture(t, root)
	options := adapterOptions("dependency-facts-missing-root")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	run := func(cached bool, patterns ...string) string {
		t.Helper()
		runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
		if cached {
			runOptions.Cache = packageAnalyzerCacheOptions(store)
		}
		loadOptions := packageAnalyzerCacheLoadOptions(root)
		loadOptions.Patterns = patterns
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			loadOptions,
		)
		if err != nil {
			t.Fatal(err)
		}
		messages := ""
		for _, file := range result.Files {
			if file.Path != adapterPath {
				continue
			}
			for _, diagnostic := range file.Diagnostics {
				messages += diagnostic.Message + "\n"
			}
		}
		return messages
	}
	// With leaf a root, mid runs before leaf has facts. Its facts must not
	// answer a later run in which leaf is a dependency that runs first.
	run(true, ".", "./leaf")
	want := run(false, ".")
	if want != "greeting=\"hello\"\n" {
		t.Fatalf("uncached message = %q", want)
	}
	if got := run(true, "."); got != want {
		t.Fatalf("cached message = %q, want %q as without a cache", got, want)
	}
}

// ageFactCacheFixture backdates every fixture file and directory, so the
// dependency fact cache does not treat them as edited during the run.
func ageFactCacheFixture(t *testing.T, root string) {
	t.Helper()
	old := time.Now().Add(-time.Hour)
	if err := filepath.WalkDir(
		root,
		func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return os.Chtimes(path, old, old)
		},
	);
		err != nil {
		t.Fatal(err)
	}
}

type markedTypeFact struct {
	Value string
}

func (*markedTypeFact) AFact() {}

type sawMarkedFact struct {
	Value string
}

func (*sawMarkedFact) AFact() {}

func TestAdaptAnalyzerDoesNotCacheFactsThroughAFilteredImport(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "z", "z.go"),
		"package z\n// EXPORTS\ntype MarkedT int\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "y", "y.go"),
		"package y\nimport \"example.com/adapter/z\"\ntype Holder struct{ V z.MarkedT }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "d", "d.go"),
		"package d\n// EXPORTS\nimport \"example.com/adapter/y\"\nvar W y.Holder\nvar X = W.V\n",
	)
	adapterPath := filepath.Join(root, "adapter.go")
	writeTypesFixture(t, adapterPath, "package adapter\nimport _ \"example.com/adapter/d\"\n")
	ageFactCacheFixture(t, root)
	// The analyzer marks MarkedT types and marks every package that uses
	// one, directly or through an import; d sees z's type only through y,
	// which the dependency filter rules out.
	analyzer := &goanalysis.Analyzer{
		Name: "markedtypes",
		Doc: "reports packages that use a marked type",
		Run: func(pass *goanalysis.Pass) (any, error) {
			for _, object := range pass.TypesInfo.Defs {
				if named, ok := object.(*types.TypeName);
					ok && strings.HasPrefix(named.Name(), "Marked") {
					pass.ExportObjectFact(
						named,
						&markedTypeFact{Value: "marked"},
					)
				}
			}
			saw := false
			for _, value := range pass.TypesInfo.Types {
				named, ok := value.Type.(*types.Named)
				if ok &&
					named.Obj().Pkg() != pass.Pkg &&
					pass.ImportObjectFact(named.Obj(), new(markedTypeFact)) {
					saw = true
				}
			}
			for _, imported := range pass.Pkg.Imports() {
				if pass.ImportPackageFact(imported, new(sawMarkedFact)) {
					saw = true
				}
			}
			if saw {
				pass.ExportPackageFact(&sawMarkedFact{Value: "saw"})
				if pass.Pkg.Name() == "adapter" {
					pass.Reportf(pass.Files[0].Package, "saw marked")
				}
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(markedTypeFact), new(sawMarkedFact)},
	}
	options := adapterOptions("filtered-import-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.DependencyFactFilter = &analysis.AnalyzerDependencyFactFilter{
		Identity: "exports-comment-v1",
		PackageMayExport: func(
			sources []analysis.AnalyzerDependencyFactSource,
		) (bool, error) {
			for _, source := range sources {
				if bytes.Contains(source.Bytes, []byte("EXPORTS")) {
					return true, nil
				}
			}
			return false, nil
		},
		Audited: true,
	}
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	run := func(cached bool, patterns ...string) string {
		t.Helper()
		runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
		if cached {
			runOptions.Cache = packageAnalyzerCacheOptions(store)
		}
		loadOptions := packageAnalyzerCacheLoadOptions(root)
		loadOptions.Patterns = patterns
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			loadOptions,
		)
		if err != nil {
			t.Fatal(err)
		}
		messages := ""
		for _, file := range result.Files {
			if file.Path != adapterPath {
				continue
			}
			for _, diagnostic := range file.Diagnostics {
				messages += diagnostic.Message + "\n"
			}
		}
		return messages
	}
	// With z a root, d runs before z has facts. Its facts must not answer
	// a later run in which z is a dependency that runs first.
	run(true, ".", "./z")
	want := run(false, ".")
	if want != "saw marked\n" {
		t.Fatalf("uncached message = %q", want)
	}
	if got := run(true, "."); got != want {
		t.Fatalf("cached message = %q, want %q as without a cache", got, want)
	}
}

func TestAdaptAnalyzerRestoresDependencyFactsWithTestVariants(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nconst _greeting_ = \"hello\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/dep\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter_test.go"),
		"package adapter\nimport \"testing\"\nfunc TestNothing(*testing.T) {}\n",
	)
	ageFactCacheFixture(t, root)
	options := adapterOptions("test-variant-dependency-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	loadOptions := packageAnalyzerCacheLoadOptions(root)
	loadOptions.Tests = true
	var results []analysis.PackageResult
	var loads []uint64
	for range 2 {
		statistics := analysis.NewStatistics()
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			analysis.RunOptions{
				Preset: rules.PresetCorrectness,
				Cache: packageAnalyzerCacheOptions(store),
				Statistics: statistics,
			},
			loadOptions,
		)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, result)
		loads = append(loads, statistics.Snapshot().PackageLoads.Calls)
	}
	// The test variants' IDs are not go list patterns; the metadata load
	// must still find the main module and restore the dependency's facts,
	// so the warm run skips the dependency wave.
	if !reflect.DeepEqual(results[1].Files, results[0].Files) || loads[1] != loads[0] - 1 {
		t.Fatalf(
			"package loads = %v; results equal = %t",
			loads,
			reflect.DeepEqual(results[1].Files, results[0].Files),
		)
	}
}

func TestAdaptAnalyzerCachesDependencyFactsInVendorMode(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "vendor", "modules.txt"), "")
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nconst _greeting_ = \"hello\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/dep\"\n",
	)
	ageFactCacheFixture(t, root)
	options := adapterOptions("vendored-dependency-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	loadOptions := packageAnalyzerCacheLoadOptions(root)
	loadOptions.ModuleMode = analysis.ModuleVendor
	loads := make([]uint64, 0, 3)
	for _, cached := range []bool{false, true, true} {
		statistics := analysis.NewStatistics()
		runOptions := analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Statistics: statistics,
		}
		if cached {
			runOptions.Cache = packageAnalyzerCacheOptions(store)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			loadOptions,
		)
		if err != nil {
			t.Fatalf("RunPackages(cache=%t) error = %v", cached, err)
		}
		if len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 1 ||
			result.Files[0].Diagnostics[0].Message != `greeting="hello"` {
			t.Fatalf("RunPackages(cache=%t) = %#v", cached, result)
		}
		loads = append(loads, statistics.Snapshot().PackageLoads.Calls)
	}
	if loads[2] != loads[1] - 1 {
		t.Fatalf("vendored package loads = %v, want the warm run to skip one wave", loads)
	}
}

func TestAdaptAnalyzerRunsDependenciesExportDataDoesNotMention(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "leaf", "leaf.go"),
		"package leaf\nimport \"fmt\"\nconst N = 1\nconst _greeting_ = \"hello\"\nvar _ = fmt.Sprint\n",
	)
	// mid's export data never mentions leaf: the constant is folded.
	writeTypesFixture(
		t,
		filepath.Join(root, "mid", "mid.go"),
		"package mid\nimport \"example.com/adapter/leaf\"\nconst _mid_ = leaf.N\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/mid\"\n",
	)
	ageFactCacheFixture(t, root)
	options := adapterOptions("unmentioned-dependency-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	var loads []uint64
	for _, cached := range []bool{false, true, true} {
		statistics := analysis.NewStatistics()
		runOptions := analysis.RunOptions{
			Preset: rules.PresetCorrectness,
			Statistics: statistics,
		}
		if cached {
			runOptions.Cache = packageAnalyzerCacheOptions(store)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			packageAnalyzerCacheLoadOptions(root),
		)
		if err != nil {
			t.Fatal(err)
		}
		// leaf's facts reach the root through mid, as go vet passes them.
		if len(result.Files) != 1 ||
			len(result.Files[0].Diagnostics) != 1 ||
			result.Files[0].Diagnostics[0].Message != `greeting="hello" mid=1` {
			t.Fatalf("RunPackages(cache=%t) = %#v", cached, result.Files)
		}
		loads = append(loads, statistics.Snapshot().PackageLoads.Calls)
	}
	// With the schedule complete, leaf and mid, which import fmt, are
	// complete and the warm run skips their wave.
	if loads[2] != loads[1] - 1 {
		t.Fatalf("package loads = %v, want the warm run to skip one wave", loads)
	}
}

func TestAdaptAnalyzerKeepsResultsWhenADependencyImportsARoot(t *testing.T) {
	t.Parallel()

	// p's external test imports helper, which imports p: the go list graph
	// reaches the root p from a dependency, so p also runs as a dependency
	// before helper. Its root run must not meet its own facts twice, and
	// cached and uncached runs must agree.
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "p", "p.go"),
		"package p\nconst _greeting_ = \"hello\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "helper", "helper.go"),
		"package helper\nimport _ \"example.com/adapter/p\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "p", "p_test.go"),
		"package p_test\nimport _ \"example.com/adapter/helper\"\n",
	)
	ageFactCacheFixture(t, root)
	options := adapterOptions("root-reached-from-dependency")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(pkgfactanalyzer.Analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	loadOptions := packageAnalyzerCacheLoadOptions(root)
	loadOptions.Patterns = []string{"./p"}
	loadOptions.Tests = true
	var results []analysis.PackageResult
	for _, cached := range []bool{false, true, true} {
		runOptions := analysis.RunOptions{Preset: rules.PresetCorrectness}
		if cached {
			runOptions.Cache = packageAnalyzerCacheOptions(store)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			loadOptions,
		)
		if err != nil {
			t.Fatalf("RunPackages(cache=%t) error = %v", cached, err)
		}
		results = append(results, result)
	}
	for index := 1; index < len(results); index++ {
		if !reflect.DeepEqual(results[index].Files, results[0].Files) {
			t.Fatalf(
				"run %d files = %#v, want %#v",
				index,
				results[index].Files,
				results[0].Files,
			)
		}
	}
}

func TestAdaptAnalyzerBuildsSSAFromCgoProcessedFiles(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("cgo needs a C compiler")
	}
	// The package's initializer assigns a global declared in a file that
	// cgo processes; buildssa needs that compiled file to build it.
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "native.go"),
		"package adapter\n// int answer(void) { return 42; }\nimport \"C\"\nvar answer = int(C.answer())\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nfunc Answer() int { return answer }\n",
	)
	built := 0
	var inspected []string
	analyzer := &goanalysis.Analyzer{
		Name: "ssauser",
		Doc: "builds the package's SSA form",
		Requires: []*goanalysis.Analyzer{buildssa.Analyzer, inspect.Analyzer},
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA).Pkg != nil {
				built++
			}
			// Steps other than buildssa, such as the inspector ctrlflow
			// reads, keep only the editable files.
			pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Preorder(
				[]ast.Node{(*ast.File)(nil)},
				func(node ast.Node) {
					inspected = append(
						inspected,
						filepath.Base(pass.Fset.File(node.Pos()).Name()),
					)
				},
			)
			return nil, nil
		},
	}
	options := adapterOptions("cgo-ssa")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	loadOptions := packageAnalyzerCacheLoadOptions(root)
	loadOptions.Env = append(
		os.Environ(),
		"CGO_ENABLED=1",
		"GOENV=off",
		"GOCACHE=" + filepath.Join(t.TempDir(), "gocache"),
	)
	if _, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		loadOptions,
	);
		err != nil {
		t.Fatalf("RunPackages() error = %v", err)
	}
	if built != 1 {
		t.Fatalf("SSA packages built = %d, want 1", built)
	}
	if !reflect.DeepEqual(inspected, []string{"adapter.go"}) {
		t.Fatalf("inspected files = %q, want the editable files only", inspected)
	}
}

func TestAdaptAnalyzerDoesNotCacheUnsupportedLocalObjectFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nfunc run() { local := 1; _ = local }\n",
	)
	runs := 0
	analyzer := &goanalysis.Analyzer{
		Name: "localfacts",
		Doc: "exports an intentionally unpersistable local object fact",
		Run: func(pass *goanalysis.Pass) (any, error) {
			runs++
			for identifier, object := range pass.TypesInfo.Defs {
				if identifier.Name == "local" {
					pass.ExportObjectFact(
						object,
						&packageScopeFact{Value: "local"},
					)
				}
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("uncacheable-local-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	runOptions := analysis.RunOptions{
		Preset: rules.PresetCorrectness,
		Cache: packageAnalyzerCacheOptions(store),
	}
	loadOptions := packageAnalyzerCacheLoadOptions(root)
	for range 2 {
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			loadOptions,
		)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
			t.Fatalf("RunPackages() = %#v", result)
		}
	}
	if runs != 2 {
		t.Fatalf("uncacheable analyzer runs = %d, want 2", runs)
	}
}

func packageAnalyzerCacheOptions(store *cache.Store) *analysis.PackageCacheOptions {
	return &analysis.PackageCacheOptions{
		Store: store,
		ToolVersion: "v0.1.0",
		BuildGoVersion: runtime.Version(),
		SourceGoVersion: "1.26",
		Configuration: cache.DigestOf([]byte("configuration")),
		FormatterMode: "glippy-v1",
	}
}

func packageAnalyzerCacheLoadOptions(root string) analysis.PackageLoadOptions {
	return analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
		Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH,
	}
}

func corruptPackageAnalyzerCache(t *testing.T, root string) {
	t.Helper()
	corrupted := 0
	if err := filepath.WalkDir(
		root,
		func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.Type().IsRegular() {
				corrupted++
				return os.WriteFile(path, []byte("corrupt"), 0o600)
			}
			return nil
		},
	);
		err != nil {
		t.Fatal(err)
	}
	if corrupted == 0 {
		t.Fatal("package analyzer cache did not contain an entry to corrupt")
	}
}

func TestAdaptAnalyzerRunsObjectFactsAcrossDependencies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "leaf", "leaf.go"),
		"package leaf\ntype T struct{}\nfunc (T) Die() { panic(\"stop\") }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nimport \"example.com/adapter/leaf\"\ntype T = leaf.T\n",
	)
	path := filepath.Join(root, "adapter.go")
	input := `package adapter

import "example.com/adapter/dep"

func Run() { dep.T{}.Die() }
`
	writeTypesFixture(t, path, input)
	analyzer := &goanalysis.Analyzer{
		Name: "objectfactconsumer",
		Doc: "reports control flow proven by an imported object fact",
		Run: func(pass *goanalysis.Pass) (any, error) {
			object, _ := pass.Pkg.Scope().Lookup("Run").(*types.Func)
			if object == nil {
				return nil, nil
			}
			cfgs := pass.ResultOf[ctrlflowanalyzer.Analyzer].(*ctrlflowanalyzer.CFGs)
			if !cfgs.NoReturn(object) {
				return nil, errors.New("Run was not proven non-returning")
			}
			for _, declaration := range pass.Files[0].Decls {
				if function, ok := declaration.(*ast.FuncDecl);
					ok && function.Name.Name == "Run" {
					pass.ReportRangef(function.Name, "imported no-return fact")
				}
			}
			return nil, nil
		},
		Requires: []*goanalysis.Analyzer{ctrlflowanalyzer.Analyzer},
	}
	options := adapterOptions("object-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	start := strings.Index(input, "Run")
	if diagnostic.RuleID != "object-facts" ||
		diagnostic.Path != path ||
		diagnostic.Range != (source.Range{Start: start, End: start + len("Run")}) ||
		diagnostic.Message != "imported no-return fact" {
		t.Fatalf("object fact diagnostic = %#v", diagnostic)
	}
}

func TestAdaptAnalyzerRunsOnlyFactStepsOnDependencies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "leaf", "leaf.go"),
		"package leaf\nfunc Die() { panic(\"stop\") }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nimport \"example.com/adapter/leaf\"\nfunc Die() { leaf.Die() }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\n\nimport \"example.com/adapter/dep\"\n\nfunc Run() { dep.Die() }\n",
	)
	var ranOn []string
	analyzer := &goanalysis.Analyzer{
		Name: "factstepconsumer",
		Doc: "records the packages it runs on and reports a proven no-return",
		Run: func(pass *goanalysis.Pass) (any, error) {
			ranOn = append(ranOn, pass.Pkg.Path())
			object, _ := pass.Pkg.Scope().Lookup("Run").(*types.Func)
			cfgs := pass.ResultOf[ctrlflowanalyzer.Analyzer].(*ctrlflowanalyzer.CFGs)
			if object != nil && cfgs.NoReturn(object) {
				pass.ReportRangef(
					pass.Files[0].Name,
					"no-return proven through dependencies",
				)
			}
			return nil, nil
		},
		Requires: []*goanalysis.Analyzer{ctrlflowanalyzer.Analyzer},
	}
	options := adapterOptions("fact-step-consumer")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	// The dependencies still export the no-return facts the root needs, but
	// the step without facts runs only on the root it reports on.
	if !slices.Equal(ranOn, []string{"example.com/adapter"}) {
		t.Fatalf("analyzer ran on %q, want only the root", ranOn)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("RunPackages() = %#v", result)
	}
}

func TestAdaptAnalyzerScopesPackageFactsToEachRoot(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "shared", "shared.go"),
		"package shared\nconst Value = 1\n",
	)
	for _, name := range []string{"left", "right"} {
		writeTypesFixture(
			t,
			filepath.Join(root, name, name + ".go"),
			"package " + name + "\nimport _ \"example.com/adapter/shared\"\n",
		)
	}
	runs := make(map[string]int)
	analyzer := &goanalysis.Analyzer{
		Name: "scopedfacts",
		Doc: "reports the package facts visible to each analyzed package",
		Run: func(pass *goanalysis.Pass) (any, error) {
			path := pass.Pkg.Path()
			runs[path]++
			pass.ExportPackageFact(&packageScopeFact{Value: path})
			visible := pass.AllPackageFacts()
			paths := make([]string, len(visible))
			for index, fact := range visible {
				paths[index] = fact.Package.Path()
			}
			pass.ReportRangef(pass.Files[0].Name, "%s", strings.Join(paths, ","))
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("scoped-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./left", "./right"},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if runs["example.com/adapter/shared"] != 1 {
		t.Fatalf("shared analyzer runs = %d, want 1", runs["example.com/adapter/shared"])
	}
	if len(result.Files) != 2 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	for _, file := range result.Files {
		if len(file.Diagnostics) != 1 {
			t.Fatalf("diagnostics for %q = %#v", file.Path, file.Diagnostics)
		}
		name := strings.TrimSuffix(filepath.Base(file.Path), ".go")
		want := "example.com/adapter/" + name + ",example.com/adapter/shared"
		if file.Diagnostics[0].Message != want {
			t.Fatalf(
				"diagnostic for %q = %q, want %q",
				file.Path,
				file.Diagnostics[0].Message,
				want,
			)
		}
	}
}

func TestAdaptAnalyzerCopiesExportedPackageFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "dep", "dep.go"), "package dep\nconst Value = 1\n")
	path := filepath.Join(root, "adapter.go")
	writeTypesFixture(t, path, "package adapter\nimport _ \"example.com/adapter/dep\"\n")
	analyzer := &goanalysis.Analyzer{
		Name: "copyfacts",
		Doc: "proves exported and imported package facts are independent copies",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.Pkg.Path() == "example.com/adapter/dep" {
				fact := &packageScopeFact{Value: "exported"}
				pass.ExportPackageFact(fact)
				fact.Value = "mutated"
				return nil, nil
			}
			fact := &packageScopeFact{Value: "dirty destination"}
			if !pass.ImportPackageFact(pass.Pkg.Imports()[0], fact) {
				return nil, errors.New("dependency fact was not imported")
			}
			pass.ReportRangef(pass.Files[0].Name, "%s", fact.Value)
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("copied-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Message != "exported" {
		t.Fatalf("RunPackages() = %#v", result)
	}
}

func TestAdaptAnalyzerRejectsUndeclaredPackageFactType(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	analyzer := &goanalysis.Analyzer{
		Name: "undeclaredfact",
		Doc: "attempts to export an undeclared package fact type",
		Run: func(pass *goanalysis.Pass) (any, error) {
			pass.ExportPackageFact(new(packageScopeFact))
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("undeclared-package-fact")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err == nil || !strings.Contains(err.Error(), "did not declare fact type") {
		t.Fatalf("RunPackages() error = %v, want undeclared fact type", err)
	}
}

func TestAdaptAnalyzerRejectsNondeterministicallyEncodedPackageFact(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	analyzer := &goanalysis.Analyzer{
		Name: "nondeterministicfact",
		Doc: "attempts to export a nondeterministically encoded package fact",
		Run: func(pass *goanalysis.Pass) (any, error) {
			pass.ExportPackageFact(new(nondeterministicPackageFact))
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(nondeterministicPackageFact)},
	}
	options := adapterOptions("nondeterministic-package-fact")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err == nil || !strings.Contains(err.Error(), "encoding is nondeterministic") {
		t.Fatalf("RunPackages() error = %v, want nondeterministic fact refusal", err)
	}
}

func TestAdaptAnalyzerRejectsNilPackageFactImport(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	analyzer := &goanalysis.Analyzer{
		Name: "nilpackagefact",
		Doc: "attempts to import a fact for a nil package",
		Run: func(pass *goanalysis.Pass) (any, error) {
			pass.ImportPackageFact(nil, new(adapterFact))
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("nil-package-fact")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err == nil || !strings.Contains(err.Error(), "package fact import requires a package") {
		t.Fatalf("RunPackages() error = %v, want nil package refusal", err)
	}
}

func TestAdaptAnalyzerStopsPackageFactGraphAfterCancellation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "dep", "dep.go"), "package dep\n")
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/dep\"\n",
	)
	ctx, cancel := context.WithCancel(context.Background())
	rootRuns := 0
	analyzer := &goanalysis.Analyzer{
		Name: "cancelfacts",
		Doc: "cancels after dependency fact execution",
		Run: func(pass *goanalysis.Pass) (any, error) {
			pass.ExportPackageFact(new(adapterFact))
			if pass.Pkg.Path() == "example.com/adapter/dep" {
				cancel()
			} else {
				rootRuns++
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("cancel-package-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		ctx,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if !errors.Is(err, context.Canceled) || rootRuns != 0 {
		t.Fatalf("RunPackages() error = %v, root runs = %d", err, rootRuns)
	}
}

func TestAdaptAnalyzerRejectsIllTypedFactDependencyWithoutOptIn(t *testing.T) {
	t.Parallel()

	producer := &goanalysis.Analyzer{
		Name: "factproducer",
		Doc: "produces facts only for well-typed packages",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	analyzer := &goanalysis.Analyzer{
		Name: "factconsumer",
		Doc: "requires facts while admitting type errors",
		RunDespiteErrors: true,
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
		Requires: []*goanalysis.Analyzer{producer},
	}
	options := adapterOptions("ill-typed-fact-dependency")
	options.Metadata.Requirement = rules.RequireTypes
	options.Metadata.RunDespiteTypeErrors = true
	options.ReadOnlyAudited = true
	_, err := analysis.AdaptAnalyzer(analyzer, options)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			`native type-error policy exceeds analyzer "factproducer" contract`,
		) {
		t.Fatalf("AdaptAnalyzer() error = %v, want prerequisite type-error refusal", err)
	}
}

func TestAdaptAnalyzerCopiesAndScopesObjectFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nfunc Second() {}\nfunc First() {}\nfunc hidden() {}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/dep\"\n",
	)
	analyzer := &goanalysis.Analyzer{
		Name: "scopedobjectfacts",
		Doc: "reports copied object facts visible to each package",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.Pkg.Path() == "example.com/adapter/dep" {
				for _, name := range []string{"Second", "First", "hidden"} {
					fact := &packageScopeFact{Value: name}
					pass.ExportObjectFact(pass.Pkg.Scope().Lookup(name), fact)
					fact.Value = "mutated"
				}
				pass.ReportRangef(pass.Files[0].Name, "dependency diagnostic")
				return nil, nil
			}
			facts := pass.AllObjectFacts()
			values := make([]string, len(facts))
			for index, item := range facts {
				fact := &packageScopeFact{Value: "dirty destination"}
				if !pass.ImportObjectFact(item.Object, fact) {
					return nil, errors.New(
						"enumerated object fact could not be imported",
					)
				}
				values[index] = fact.Value
			}
			pass.ReportRangef(pass.Files[0].Name, "%s", strings.Join(values, ","))
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("scoped-object-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Message != "Second,First" {
		t.Fatalf("RunPackages() = %#v", result)
	}
}

func TestAdaptAnalyzerOrdersIndistinguishableSyntheticObjectFacts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	analyzer := &goanalysis.Analyzer{
		Name: "syntheticobjectfacts",
		Doc: "reports a deterministic order for synthetic object facts",
		Run: func(pass *goanalysis.Pass) (any, error) {
			signature := types.NewSignatureType(nil, nil, nil, nil, nil, false)
			for _, value := range []string{"second", "first"} {
				object := types.NewFunc(
					token.NoPos,
					pass.Pkg,
					"Synthetic",
					signature,
				)
				pass.ExportObjectFact(object, &packageScopeFact{Value: value})
			}
			facts := pass.AllObjectFacts()
			values := make([]string, len(facts))
			for index, item := range facts {
				values[index] = item.Fact.(*packageScopeFact).Value
			}
			pass.ReportRangef(pass.Files[0].Name, "%s", strings.Join(values, ","))
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("synthetic-object-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].Message != "first,second" {
		t.Fatalf("RunPackages() = %#v", result)
	}
}

func TestAdaptAnalyzerRejectsInvalidObjectFactOperations(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "dep", "dep.go"), "package dep\nconst Value = 1\n")
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport _ \"example.com/adapter/dep\"\n",
	)
	tests := []struct {
		name string
		run func(*goanalysis.Pass)
		wantError string
	}{
		{
			name: "nil import",
			run: func(pass *goanalysis.Pass) {
				pass.ImportObjectFact(nil, new(adapterFact))
			},
			wantError: "object fact import requires an object",
		},
		{
			name: "nil export",
			run: func(pass *goanalysis.Pass) {
				pass.ExportObjectFact(nil, new(adapterFact))
			},
			wantError: "object fact export requires an object",
		},
		{
			name: "foreign export",
			run: func(pass *goanalysis.Pass) {
				if len(pass.Pkg.Imports()) != 0 {
					pass.ExportObjectFact(
						pass.Pkg.Imports()[0].Scope().Lookup("Value"),
						new(adapterFact),
					)
				}
			},
			wantError: "cannot export object fact",
		},
		{
			name: "undeclared export",
			run: func(pass *goanalysis.Pass) {
				if object := pass.Pkg.Scope().Lookup("Value"); object != nil {
					pass.ExportObjectFact(object, new(packageScopeFact))
				}
			},
			wantError: "did not declare fact type",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				options := adapterOptions(
					"invalid-object-facts-" +
						strings.ReplaceAll(test.name, " ", "-"),
				)
				options.Metadata.Requirement = rules.RequireTypes
				options.ReadOnlyAudited = true
				adapted, err := analysis.AdaptAnalyzer(
					&goanalysis.Analyzer{
						Name: "invalidobjectfacts" +
							strings.ReplaceAll(test.name, " ", ""),
						Doc: "attempts an invalid object fact operation",
						Run: func(pass *goanalysis.Pass) (any, error) {
							test.run(pass)
							return nil, nil
						},
						FactTypes: []goanalysis.Fact{new(adapterFact)},
					},
					options,
				)
				if err != nil {
					t.Fatal(err)
				}
				registry, err := rules.NewRegistry(adapted)
				if err != nil {
					t.Fatal(err)
				}
				_, err = analysis.RunPackages(
					context.Background(),
					registry,
					analysis.RunOptions{Preset: rules.PresetCorrectness},
					analysis.PackageLoadOptions{
						Dir: root,
						Patterns: []string{"."},
						ModuleMode: analysis.ModuleReadonly,
					},
				)
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf(
						"RunPackages() error = %v, want %q",
						err,
						test.wantError,
					)
				}
			},
		)
	}
}

func TestAdaptAnalyzerRejectsTypedPrerequisiteRuntimeViolations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		result any
		report bool
		wantError string
	}{
		{name: "result type", result: 42, wantError: "returned result type int"},
		{
			name: "diagnostic",
			result: "ready",
			report: true,
			wantError: "reported diagnostics",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				root := t.TempDir()
				writeTypesFixture(
					t,
					filepath.Join(root, "go.mod"),
					"module example.com/adapter\n\ngo 1.26.0\n",
				)
				writeTypesFixture(
					t,
					filepath.Join(root, "adapter.go"),
					"package adapter\n",
				)
				prerequisite := &goanalysis.Analyzer{
					Name: "invalidprerequisite",
					Doc: "violates the prerequisite contract",
					ResultType: reflect.TypeFor[string](),
					Run: func(pass *goanalysis.Pass) (any, error) {
						if test.report {
							pass.ReportRangef(
								pass.Files[0].Name,
								"unexpected prerequisite diagnostic",
							)
						}
						return test.result, nil
					},
				}
				upstream := &goanalysis.Analyzer{
					Name: "invalidroot",
					Doc: "depends on an invalid prerequisite",
					Requires: []*goanalysis.Analyzer{prerequisite},
					Run: func(*goanalysis.Pass) (any, error) {
						return nil, nil
					},
				}
				options := adapterOptions("invalid-prerequisite")
				options.Metadata.Requirement = rules.RequireTypes
				options.ReadOnlyAudited = true
				adapted, err := analysis.AdaptAnalyzer(upstream, options)
				if err != nil {
					t.Fatal(err)
				}
				registry, err := rules.NewRegistry(adapted)
				if err != nil {
					t.Fatal(err)
				}
				_, err = analysis.RunPackages(
					context.Background(),
					registry,
					analysis.RunOptions{Preset: rules.PresetCorrectness},
					analysis.PackageLoadOptions{
						Dir: root,
						Patterns: []string{"."},
						ModuleMode: analysis.ModuleReadonly,
					},
				)
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf(
						"RunPackages() error = %v, want %q",
						err,
						test.wantError,
					)
				}
			},
		)
	}
}

func TestAdaptAnalyzerOwnsEachPhysicalTestVariantSourceOnce(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	paths := []string{
		filepath.Join(root, "adapter.go"),
		filepath.Join(root, "adapter_test.go"),
		filepath.Join(root, "external_test.go"),
	}
	writeTypesFixture(t, paths[0], "package adapter\nconst Value = 1\n")
	writeTypesFixture(
		t,
		paths[1],
		`package adapter

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(m.Run()) }
`,
	)
	writeTypesFixture(
		t,
		paths[2],
		`package adapter_test

import (
	"testing"

	"example.com/adapter"
)

func TestValue(t *testing.T) {
	if adapter.Value != 1 { t.Fatal(adapter.Value) }
}
`,
	)
	upstream := &goanalysis.Analyzer{
		Name: "variantownership",
		Doc: "reports every package source",
		Run: func(pass *goanalysis.Pass) (any, error) {
			for _, file := range pass.Files {
				pass.ReportRangef(file.Name, "package source")
			}
			return nil, nil
		},
	}
	options := adapterOptions("variant-ownership")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Tests: true,
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	gotPaths := make([]string, 0, len(result.Files))
	for _, file := range result.Files {
		if len(file.Diagnostics) != 1 {
			t.Fatalf("variant source diagnostics = %#v", result)
		}
		gotPaths = append(gotPaths, file.Path)
	}
	if !reflect.DeepEqual(gotPaths, paths) {
		t.Fatalf("variant source paths = %#v, want %#v", gotPaths, paths)
	}
}

func TestAdaptAnalyzerTypedPassUsesLoadOwnedPackageData(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "adapter.go")
	writeTypesFixture(t, path, "package adapter\nconst Value = 1\n")
	overlay := []byte("package adapter\nconst Value = 2\n")
	upstream := &goanalysis.Analyzer{
		Name: "typedpass",
		Doc: "checks the typed package pass",
		Run: func(pass *goanalysis.Pass) (any, error) {
			if pass.Pkg == nil ||
				pass.Pkg.Path() != "example.com/adapter" ||
				pass.TypesInfo == nil ||
				pass.TypesSizes == nil ||
				len(pass.Files) != 1 ||
				len(pass.ResultOf) != 0 ||
				pass.Module == nil ||
				pass.Module.Path != "example.com/adapter" ||
				len(pass.TypeErrors) != 0 ||
				len(pass.OtherFiles) != 0 ||
				len(pass.IgnoredFiles) != 0 {
				return nil, errors.New(
					"typed adapter pass omitted or invented package data",
				)
			}
			filename := pass.Fset.PositionFor(pass.Files[0].Pos(), false).Filename
			contents, err := pass.ReadFile(filename)
			if err != nil || string(contents) != string(overlay) {
				return nil, errors.New(
					"typed adapter pass did not expose overlay bytes",
				)
			}
			contents[0] = 'X'
			contents, err = pass.ReadFile(filename)
			if err != nil || string(contents) != string(overlay) {
				return nil, errors.New(
					"typed adapter pass exposed mutable source bytes",
				)
			}
			if _, err := pass.ReadFile(filepath.Join(root, "outside.go")); err == nil {
				return nil, errors.New("typed adapter pass read an undeclared file")
			}
			pass.ReportRangef(pass.Files[0].Name, "typed package")
			return nil, nil
		},
	}
	options := adapterOptions("typed-pass")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
			Overlay: map[string][]byte{path: overlay},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	loadedSource, found := result.Sources.Lookup(path)
	if !found ||
		result.Files[0].Digest != loadedSource.Digest() ||
		result.Files[0].Diagnostics[0].Digest != loadedSource.Digest() {
		t.Fatalf("typed adapter source identity = %#v, found %t", result.Files[0], found)
	}
}

func TestAdaptAnalyzerRunsTypedPackagesAfterNativeSSA(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\nfunc run() {}\n")
	order := make([]string, 0, 2)
	native := ssaRule{
		metadata: ssaMetadata("native-ssa"),
		run: func(*rules.SSAContext) ([]rules.Finding, error) {
			order = append(order, "native")
			return nil, nil
		},
	}
	upstream := &goanalysis.Analyzer{
		Name: "afterssa",
		Doc: "records package adapter ordering",
		Run: func(*goanalysis.Pass) (any, error) {
			order = append(order, "adapted")
			return nil, nil
		},
	}
	options := adapterOptions("adapted-package")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted, native)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	);
		err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"native", "adapted"}) {
		t.Fatalf("analysis order = %#v", order)
	}
}

func TestAdaptAnalyzerRejectsCrossFilePackageDiagnostics(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "a.go"), "package adapter\nconst A = 1\n")
	writeTypesFixture(t, filepath.Join(root, "b.go"), "package adapter\nconst B = 2\n")
	upstream := &goanalysis.Analyzer{
		Name: "crossfile",
		Doc: "reports cross-file related information",
		Run: func(pass *goanalysis.Pass) (any, error) {
			files := make(map[string]*ast.File, len(pass.Files))
			for _, file := range pass.Files {
				files[pass.Fset.PositionFor(file.Pos(), false).Filename] = file
			}
			first := files[filepath.Join(root, "a.go")]
			second := files[filepath.Join(root, "b.go")]
			pass.Report(
				goanalysis.Diagnostic{
					Pos: first.Name.Pos(),
					End: first.Name.End(),
					Message: "cross-file diagnostic",
					Related: []goanalysis.RelatedInformation{
						{
							Pos: second.Name.Pos(),
							End: second.Name.End(),
							Message: "other file",
						},
					},
				},
			)
			return nil, nil
		},
	}
	options := adapterOptions("cross-file")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err == nil ||
		!strings.Contains(err.Error(), "related range 0 belongs to another source file") {
		t.Fatalf("RunPackages() error = %v", err)
	}
}

func TestAdaptAnalyzerRejectsCrossFilePackageFixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "a.go"), "package adapter\nconst A = 1\n")
	writeTypesFixture(t, filepath.Join(root, "b.go"), "package adapter\nconst B = 2\n")
	upstream := &goanalysis.Analyzer{
		Name: "crossfilefix",
		Doc: "offers a cross-file package fix",
		Run: func(pass *goanalysis.Pass) (any, error) {
			files := make(map[string]*ast.File, len(pass.Files))
			for _, file := range pass.Files {
				files[pass.Fset.PositionFor(file.Pos(), false).Filename] = file
			}
			first := files[filepath.Join(root, "a.go")]
			second := files[filepath.Join(root, "b.go")]
			pass.Report(
				goanalysis.Diagnostic{
					Pos: first.Name.Pos(),
					End: first.Name.End(),
					Message: "cross-file fix",
					SuggestedFixes: []goanalysis.SuggestedFix{
						{
							Message: "Replace other file",
							TextEdits: []goanalysis.TextEdit{
								{
									Pos: second.Name.Pos(),
									End: second.Name.End(),
									NewText: []byte("changed"),
								},
							},
						},
					},
				},
			)
			return nil, nil
		},
	}
	options := adapterOptions("cross-file-fix")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.SuggestedFixes = []analysis.AnalyzerFixMapping{
		{
			Message: "Replace other file",
			Name: "replace-other",
			Description: "replace other file",
		},
	}
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err == nil || !strings.Contains(err.Error(), "edit 0 belongs to another source file") {
		t.Fatalf("RunPackages() error = %v", err)
	}
}

func TestAdaptAnalyzerHonorsGeneratedPackagePolicy(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by test. DO NOT EDIT.\npackage adapter\n",
	)
	var skippedRuns, enabledRuns int
	newAdapter := func(id string, runOnGenerated bool, runs *int) rules.Rule {
		upstream := &goanalysis.Analyzer{
			Name: strings.ReplaceAll(id, "-", ""),
			Doc: "records generated package scheduling",
			Run: func(pass *goanalysis.Pass) (any, error) {
				(*runs)++
				pass.ReportRangef(pass.Files[0].Name, "generated package")
				return nil, nil
			},
		}
		options := adapterOptions(id)
		options.Metadata.Requirement = rules.RequireTypes
		options.Metadata.RunOnGenerated = runOnGenerated
		options.ReadOnlyAudited = true
		adapted, err := analysis.AdaptAnalyzer(upstream, options)
		if err != nil {
			t.Fatal(err)
		}
		return adapted
	}
	registry, err := rules.NewRegistry(
		newAdapter("generated-package-disabled", false, &skippedRuns),
		newAdapter("generated-package-enabled", true, &enabledRuns),
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if skippedRuns != 0 ||
		enabledRuns != 1 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].RuleID != "generated-package-enabled" {
		t.Fatalf(
			"generated package result = disabled %d, enabled %d, %#v",
			skippedRuns,
			enabledRuns,
			result,
		)
	}
}

func TestAdaptAnalyzerHonorsTypedPackageErrorPolicy(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nvar Value = missing\n",
	)
	var skippedRuns, enabledRuns int
	newAdapter := func(id string, runDespiteErrors bool, runs *int) rules.Rule {
		upstream := &goanalysis.Analyzer{
			Name: strings.ReplaceAll(id, "-", ""),
			Doc: "records ill-typed package scheduling",
			RunDespiteErrors: runDespiteErrors,
			Run: func(pass *goanalysis.Pass) (any, error) {
				(*runs)++
				if len(pass.TypeErrors) == 0 {
					return nil, errors.New(
						"ill-typed adapter pass omitted type errors",
					)
				}
				pass.ReportRangef(pass.Files[0].Name, "ill-typed package")
				return nil, nil
			},
		}
		options := adapterOptions(id)
		options.Metadata.Requirement = rules.RequireTypes
		options.Metadata.RunDespiteTypeErrors = runDespiteErrors
		options.ReadOnlyAudited = true
		adapted, err := analysis.AdaptAnalyzer(upstream, options)
		if err != nil {
			t.Fatal(err)
		}
		return adapted
	}
	registry, err := rules.NewRegistry(
		newAdapter("typed-errors-disabled", false, &skippedRuns),
		newAdapter("typed-errors-enabled", true, &enabledRuns),
	)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if skippedRuns != 0 ||
		enabledRuns != 1 ||
		len(result.LoadDiagnostics) == 0 ||
		len(result.Files) != 1 ||
		len(result.Files[0].Diagnostics) != 1 ||
		result.Files[0].Diagnostics[0].RuleID != "typed-errors-enabled" {
		t.Fatalf(
			"ill-typed package result = disabled %d, enabled %d, %#v",
			skippedRuns,
			enabledRuns,
			result,
		)
	}
}

func TestAdaptAnalyzerPreservesCancellationAfterTypedPackageRun(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "adapter.go"), "package adapter\n")
	ctx, cancel := context.WithCancel(context.Background())
	upstream := &goanalysis.Analyzer{
		Name: "typedcancel",
		Doc: "cancels after typed package execution",
		Run: func(pass *goanalysis.Pass) (any, error) {
			cancel()
			pass.ReportRangef(pass.Files[0].Name, "diagnostic after cancellation")
			return nil, nil
		},
	}
	options := adapterOptions("typed-cancel")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	_, err = analysis.RunPackages(
		ctx,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RunPackages() error = %v, want context cancellation", err)
	}
}

func TestAdaptAnalyzerMapsTypedPackageSuggestedFixes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	path := filepath.Join(root, "adapter.go")
	input := "package adapter\nconst Value = 1\n"
	writeTypesFixture(t, path, input)
	upstream := &goanalysis.Analyzer{
		Name: "typedfix",
		Doc: "offers a same-file typed package fix",
		Run: func(pass *goanalysis.Pass) (any, error) {
			declaration := pass.Files[0].Decls[0].(*ast.GenDecl)
			value := declaration.Specs[0].(*ast.ValueSpec).Values[0]
			pass.Report(
				goanalysis.Diagnostic{
					Pos: value.Pos(),
					End: value.End(),
					Message: "replace the value",
					SuggestedFixes: []goanalysis.SuggestedFix{
						{
							Message: "Replace value",
							TextEdits: []goanalysis.TextEdit{
								{
									Pos: value.Pos(),
									End: value.End(),
									NewText: []byte("2"),
								},
							},
						},
					},
				},
			)
			return nil, nil
		},
	}
	options := adapterOptions("typed-fix")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	options.SuggestedFixes = []analysis.AnalyzerFixMapping{
		{
			Message: "Replace value",
			Name: "replace-value",
			Description: "replace the value",
			Safety: rules.FixSafe,
			Audited: true,
			RequiredImports: []rules.ImportRequirement{{Path: "net", Name: "net"}},
		},
	}
	adapted, err := analysis.AdaptAnalyzer(upstream, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 1 {
		t.Fatalf("RunPackages() = %#v", result)
	}
	diagnostic := result.Files[0].Diagnostics[0]
	start := strings.LastIndex(input, "1")
	if diagnostic.Path != path ||
		len(diagnostic.Fixes) != 1 ||
		diagnostic.Fixes[0].Name != "replace-value" ||
		diagnostic.Fixes[0].Safety != rules.FixSafe ||
		!reflect.DeepEqual(
			diagnostic.Fixes[0].RequiredImports,
			[]rules.ImportRequirement{{Path: "net", Name: "net"}},
		) ||
		len(diagnostic.Fixes[0].Edits) != 1 ||
		diagnostic.Fixes[0].Edits[0] !=
			(rules.Edit{
				Range: source.Range{Start: start, End: start + 1},
				NewText: "2",
			}) {
		t.Fatalf("typed package fix = %#v", diagnostic)
	}
}

func TestAdaptAnalyzerMapsExplicitlyAuditedSafeFixes(t *testing.T) {
	t.Parallel()

	adapted, err := analysis.AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "safe",
			Doc: "offers an audited safe fix",
			Run: func(pass *goanalysis.Pass) (any, error) {
				pass.Report(
					goanalysis.Diagnostic{
						Pos: pass.Files[0].Name.Pos(),
						End: pass.Files[0].Name.End(),
						Message: "package name spelling can be preserved",
						SuggestedFixes: []goanalysis.SuggestedFix{
							{
								Message: "Preserve package name",
								TextEdits: []goanalysis.TextEdit{
									{
										Pos: pass.
											Files[0].
											Name.
											Pos(),
										End: pass.
											Files[0].
											Name.
											End(),
										NewText: []byte(
											"sample",
										),
									},
								},
							},
						},
					},
				)
				return nil, nil
			},
		},
		analysis.AnalyzerAdapterOptions{
			Metadata: analysisMetadata("safe-analyzer", rules.NodeFile, false),
			SuggestedFixes: []analysis.AnalyzerFixMapping{
				{
					Message: "Preserve package name",
					Name: "preserve-package",
					Description: "preserve the package name spelling",
					Safety: rules.FixSafe,
					Audited: true,
				},
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	metadata := adapted.Metadata()
	if len(metadata.Fixes) != 1 || metadata.Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("adapted fix metadata = %#v", metadata.Fixes)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("/project/source.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 ||
		len(result.Diagnostics[0].Fixes) != 1 ||
		result.Diagnostics[0].Fixes[0].Safety != rules.FixSafe {
		t.Fatalf("adapted diagnostics = %#v", result.Diagnostics)
	}
}

func TestAdaptAnalyzerIsolatesAnalyzerMutationsFromOtherAdapters(t *testing.T) {
	t.Parallel()

	file, err := source.Load("/project/source.go", []byte("package sample\nfunc run() {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	mutator, err := analysis.AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "mutator",
			Doc: "mutates its isolated syntax view",
			Run: func(pass *goanalysis.Pass) (any, error) {
				pass.Files[0].Name.Name = "changed"
				return nil, nil
			},
		},
		analysis.AnalyzerAdapterOptions{
			Metadata: analysisMetadata("a-mutator", rules.NodeFile, false),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	observer, err := analysis.AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "observer",
			Doc: "observes the original isolated syntax view",
			Run: func(pass *goanalysis.Pass) (any, error) {
				if pass.Files[0].Name.Name != "sample" {
					return nil, errors.New(
						"another analyzer mutated the syntax view",
					)
				}
				pass.ReportRangef(
					pass.Files[0].Name,
					"package name remained isolated",
				)
				return nil, nil
			},
		},
		analysis.AnalyzerAdapterOptions{
			Metadata: analysisMetadata("b-observer", rules.NodeFile, false),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(observer, mutator)
	if err != nil {
		t.Fatal(err)
	}

	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].RuleID != "b-observer" {
		t.Fatalf("isolated adapter diagnostics = %#v", result.Diagnostics)
	}
}

func TestAdaptAnalyzerIsolatesAnalyzerDescriptorMutationsBetweenRuns(t *testing.T) {
	t.Parallel()

	runs := 0
	adapted, err := analysis.AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "descriptor",
			Doc: "mutates the pass analyzer descriptor",
			Run: func(pass *goanalysis.Pass) (any, error) {
				runs++
				pass.Analyzer.Run = func(*goanalysis.Pass) (any, error) {
					return nil, errors.New(
						"mutated analyzer descriptor escaped its run",
					)
				}
				return nil, nil
			},
		},
		adapterOptions("descriptor-analyzer"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("/project/source.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if _, err := analysis.Run(
			context.Background(),
			file,
			registry,
			analysis.RunOptions{Preset: rules.PresetCorrectness},
		);
			err != nil {
			t.Fatal(err)
		}
	}
	if runs != 2 {
		t.Fatalf("original analyzer runs = %d, want 2", runs)
	}
}

func TestAdaptAnalyzerHonorsGeneratedFilePolicy(t *testing.T) {
	t.Parallel()

	var skippedRuns, enabledRuns int
	newAdapter := func(id string, generated bool, runs *int) rules.Rule {
		adapted, err := analysis.AdaptAnalyzer(
			&goanalysis.Analyzer{
				Name: strings.ReplaceAll(id, "-", ""),
				Doc: "records generated-file scheduling",
				Run: func(*goanalysis.Pass) (any, error) {
					(*runs)++
					return nil, nil
				},
			},
			analysis.AnalyzerAdapterOptions{
				Metadata: analysisMetadata(id, rules.NodeFile, generated),
			},
		)
		if err != nil {
			t.Fatal(err)
		}
		return adapted
	}
	registry, err := rules.NewRegistry(
		newAdapter("generated-disabled", false, &skippedRuns),
		newAdapter("generated-enabled", true, &enabledRuns),
	)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load(
		"/project/generated.go",
		[]byte("// Code generated by test. DO NOT EDIT.\npackage generated\n"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
	);
		err != nil {
		t.Fatal(err)
	}
	if skippedRuns != 0 || enabledRuns != 1 {
		t.Fatalf(
			"generated analyzer runs = disabled %d, enabled %d",
			skippedRuns,
			enabledRuns,
		)
	}
}

func TestAdaptAnalyzerDiagnosticsShareNativeDeterministicOrdering(t *testing.T) {
	t.Parallel()

	file, err := source.Load(
		"/project/source.go",
		[]byte("package sample\nfunc run() { target() }\n"),
	)
	if err != nil {
		t.Fatal(err)
	}
	adapted, err := analysis.AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "adapted",
			Doc: "reports the target call",
			Run: func(pass *goanalysis.Pass) (any, error) {
				ast.Inspect(
					pass.Files[0],
					func(node ast.Node) bool {
						if call, ok := node.(*ast.CallExpr); ok {
							pass.ReportRangef(
								call,
								"adapted diagnostic",
							)
						}
						return true
					},
				)
				return nil, nil
			},
		},
		adapterOptions("z-adapted"),
	)
	if err != nil {
		t.Fatal(err)
	}
	native := syntaxRule{
		metadata: analysisMetadata("a-native", rules.NodeCallExpr, false),
		run: func(ctx *rules.Context, node ast.Node) ([]rules.Finding, error) {
			sourceRange, err := ctx.Range(node)
			if err != nil {
				return nil, err
			}
			return []rules.Finding{
				{
					MessageKey: "native",
					Message: "native diagnostic",
					Range: sourceRange,
				},
			}, nil
		},
	}
	registry, err := rules.NewRegistry(adapted, native)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.Run(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Diagnostics) != 2 {
		t.Fatalf("mixed diagnostics = %#v", result.Diagnostics)
	}
	if got, want := []string{
		result.Diagnostics[0].RuleID,
		result.Diagnostics[1].RuleID,
	}, []string{"a-native", "z-adapted"};
		!reflect.DeepEqual(got, want) {
		t.Fatalf("mixed diagnostic order = %#v, want %#v", got, want)
	}
}

func TestAdaptAnalyzerPreservesCancellationObservedDuringAnalyzerRun(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	adapted, err := analysis.AdaptAnalyzer(
		&goanalysis.Analyzer{
			Name: "canceling",
			Doc: "observes cancellation after analyzer execution",
			Run: func(pass *goanalysis.Pass) (any, error) {
				cancel()
				pass.ReportRangef(
					pass.Files[0].Name,
					"diagnostic after cancellation",
				)
				return nil, nil
			},
		},
		adapterOptions("canceling-analyzer"),
	)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	file, err := source.Load("/project/source.go", []byte("package sample\n"))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := analysis.Run(
		ctx,
		file,
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
	);
		!errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context cancellation", err)
	}
}

func TestAdaptAnalyzerRejectsUnsupportedAnalyzerContracts(t *testing.T) {
	t.Parallel()

	validRun := func(*goanalysis.Pass) (any, error) {
		return nil, nil
	}
	prerequisite := &goanalysis.Analyzer{
		Name: "prerequisite",
		Doc: "prerequisite",
		Run: validRun,
	}
	flagged := &goanalysis.Analyzer{Name: "flagged", Doc: "flagged", Run: validRun}
	flagged.Flags.Init("flagged", flag.ContinueOnError)
	flagged.Flags.Bool("enabled", false, "enable analysis")
	tests := []struct {
		name string
		analyzer *goanalysis.Analyzer
		options analysis.AnalyzerAdapterOptions
		wantError string
	}{
		{
			name: "nil",
			analyzer: nil,
			options: adapterOptions("nil-analyzer"),
			wantError: "nil analyzer",
		},
		{
			name: "prerequisites",
			analyzer: &goanalysis.Analyzer{
				Name: "requires",
				Doc: "requires another analyzer",
				Run: validRun,
				Requires: []*goanalysis.Analyzer{prerequisite},
			},
			options: adapterOptions("requires-analyzer"),
			wantError: "prerequisite",
		},
		{
			name: "typed prerequisite flags",
			analyzer: &goanalysis.Analyzer{
				Name: "requiresflags",
				Doc: "requires flags",
				Run: validRun,
				Requires: []*goanalysis.Analyzer{flagged},
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("requires-flags")
				options.Metadata.Requirement = rules.RequireTypes
				options.ReadOnlyAudited = true
				return options
			}(),
			wantError: "flagged\" flags",
		},
		{
			name: "facts",
			analyzer: &goanalysis.Analyzer{
				Name: "facts",
				Doc: "uses facts",
				Run: validRun,
				FactTypes: []goanalysis.Fact{new(adapterFact)},
			},
			options: adapterOptions("facts-analyzer"),
			wantError: "facts",
		},
		{
			name: "result",
			analyzer: &goanalysis.Analyzer{
				Name: "result",
				Doc: "returns a result",
				Run: validRun,
				ResultType: reflect.TypeFor[string](),
			},
			options: adapterOptions("result-analyzer"),
			wantError: "result",
		},
		{
			name: "flags",
			analyzer: flagged,
			options: adapterOptions("flagged-analyzer"),
			wantError: "flags",
		},
		{
			name: "unbound native options",
			analyzer: &goanalysis.Analyzer{
				Name: "options",
				Doc: "declares no flags",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("option-analyzer")
				options.Metadata.Options = []rules.OptionMetadata{
					{
						Name: "enabled",
						Summary: "enable analysis",
						Kind: rules.OptionBoolean,
						Required: true,
					},
				}
				return options
			}(),
			wantError: "native option \"enabled\" has no analyzer flag binding",
		},
		{
			name: "predeclared native fixes",
			analyzer: &goanalysis.Analyzer{
				Name: "fixes",
				Doc: "declares fixes twice",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("fix-metadata")
				options.Metadata.Fixes = []rules.FixMetadata{
					{
						Name: "rewrite",
						Description: "rewrite source",
						Safety: rules.FixSuggestion,
					},
				}
				return options
			}(),
			wantError: "fix metadata",
		},
		{
			name: "unaudited safe fix",
			analyzer: &goanalysis.Analyzer{
				Name: "safe",
				Doc: "offers a safe fix",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("safe-analyzer")
				options.SuggestedFixes = []analysis.AnalyzerFixMapping{
					{
						Message: "Rewrite",
						Name: "rewrite",
						Description: "rewrite source",
						Safety: rules.FixSafe,
					},
				}
				return options
			}(),
			wantError: "audit",
		},
		{
			name: "audit on suggestion",
			analyzer: &goanalysis.Analyzer{
				Name: "suggestion",
				Doc: "offers a suggestion",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("suggestion-analyzer")
				options.SuggestedFixes = []analysis.AnalyzerFixMapping{
					{
						Message: "Rewrite",
						Name: "rewrite",
						Description: "rewrite source",
						Audited: true,
					},
				}
				return options
			}(),
			wantError: "audit applies only",
		},
		{
			name: "incomplete fix mapping",
			analyzer: &goanalysis.Analyzer{
				Name: "incomplete",
				Doc: "offers an incomplete fix",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("incomplete-analyzer")
				options.SuggestedFixes = []analysis.AnalyzerFixMapping{
					{Message: "Rewrite"},
				}
				return options
			}(),
			wantError: "incomplete",
		},
		{
			name: "duplicate fix message",
			analyzer: &goanalysis.Analyzer{
				Name: "duplicatemessage",
				Doc: "duplicates a fix message",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("duplicate-message")
				options.SuggestedFixes = []analysis.AnalyzerFixMapping{
					{
						Message: "Rewrite",
						Name: "rewrite-one",
						Description: "rewrite source one",
					},
					{
						Message: "Rewrite",
						Name: "rewrite-two",
						Description: "rewrite source two",
					},
				}
				return options
			}(),
			wantError: "duplicate suggested-fix message",
		},
		{
			name: "duplicate native fix name",
			analyzer: &goanalysis.Analyzer{
				Name: "duplicatename",
				Doc: "duplicates a native fix name",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("duplicate-name")
				options.SuggestedFixes = []analysis.AnalyzerFixMapping{
					{
						Message: "Rewrite one",
						Name: "rewrite",
						Description: "rewrite source one",
					},
					{
						Message: "Rewrite two",
						Name: "rewrite",
						Description: "rewrite source two",
					},
				}
				return options
			}(),
			wantError: "duplicate native fix name",
		},
		{
			name: "invalid fix safety",
			analyzer: &goanalysis.Analyzer{
				Name: "invalidsafety",
				Doc: "offers an invalid fix safety",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("invalid-safety")
				options.SuggestedFixes = []analysis.AnalyzerFixMapping{
					{
						Message: "Rewrite",
						Name: "rewrite",
						Description: "rewrite source",
						Safety: "trusted",
					},
				}
				return options
			}(),
			wantError: "invalid fix safety",
		},
		{
			name: "invalid required import",
			analyzer: &goanalysis.Analyzer{
				Name: "invalidrequiredimport",
				Doc: "offers an invalid required import",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("invalid-required-import")
				options.SuggestedFixes = []analysis.AnalyzerFixMapping{
					{
						Message: "Rewrite",
						Name: "rewrite",
						Description: "rewrite source",
						RequiredImports: []rules.ImportRequirement{
							{Path: "bad path", Name: "bad"},
						},
					},
				}
				return options
			}(),
			wantError: "invalid required import",
		},
		{
			name: "typed metadata without read-only audit",
			analyzer: &goanalysis.Analyzer{
				Name: "typed",
				Doc: "declares typed metadata",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("typed-analyzer")
				options.Metadata.Requirement = rules.RequireTypes
				return options
			}(),
			wantError: "read-only analyzer audit",
		},
		{
			name: "typed metadata exceeds type-error contract",
			analyzer: &goanalysis.Analyzer{
				Name: "typederrors",
				Doc: "rejects type errors",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("typed-errors")
				options.Metadata.Requirement = rules.RequireTypes
				options.Metadata.RunDespiteTypeErrors = true
				options.ReadOnlyAudited = true
				return options
			}(),
			wantError: "type-error policy exceeds",
		},
		{
			name: "typed prerequisite rejects type errors",
			analyzer: &goanalysis.Analyzer{
				Name: "typedrooterrors",
				Doc: "runs despite type errors",
				Run: validRun,
				RunDespiteErrors: true,
				Requires: []*goanalysis.Analyzer{
					{
						Name: "typedprerequisiteerrors",
						Doc: "rejects type errors",
						Run: validRun,
					},
				},
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("typed-root-errors")
				options.Metadata.Requirement = rules.RequireTypes
				options.Metadata.RunDespiteTypeErrors = true
				options.ReadOnlyAudited = true
				return options
			}(),
			wantError: "typedprerequisiteerrors\" contract",
		},
		{
			name: "unsupported tier metadata",
			analyzer: &goanalysis.Analyzer{
				Name: "ssa",
				Doc: "declares SSA metadata",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("ssa-analyzer")
				options.Metadata.Requirement = rules.RequireSSA
				return options
			}(),
			wantError: "syntax or types requirement",
		},
		{
			name: "node metadata",
			analyzer: &goanalysis.Analyzer{
				Name: "node",
				Doc: "declares node metadata",
				Run: validRun,
			},
			options: func() analysis.AnalyzerAdapterOptions {
				options := adapterOptions("node-analyzer")
				options.Metadata.NodeInterests = []rules.NodeKind{
					rules.NodeCallExpr,
				}
				return options
			}(),
			wantError: "only file interest",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				if _, err := analysis.AdaptAnalyzer(test.analyzer, test.options);
					err == nil ||
						!strings.Contains(err.Error(), test.wantError) {
					t.Fatalf(
						"AdaptAnalyzer() error = %v, want %q",
						err,
						test.wantError,
					)
				}
			},
		)
	}
}

func TestAdaptAnalyzerRejectsUnsupportedRuntimeResults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		analyzerURL string
		run func(*goanalysis.Pass) (any, error)
		wantError string
	}{
		{
			name: "panic",
			run: func(*goanalysis.Pass) (any, error) {
				panic("boom")
			},
			wantError: "panicked",
		},
		{
			name: "undeclared suggested fix",
			run: func(pass *goanalysis.Pass) (any, error) {
				pass.Report(
					goanalysis.Diagnostic{
						Pos: pass.Files[0].Name.Pos(),
						Message: "problem",
						SuggestedFixes: []goanalysis.SuggestedFix{
							{Message: "Unknown fix"},
						},
					},
				)
				return nil, nil
			},
			wantError: "undeclared suggested fix",
		},
		{
			name: "foreign position",
			run: func(pass *goanalysis.Pass) (any, error) {
				other := pass.Fset.AddFile("other.go", -1, 4)
				other.SetLinesForContent([]byte("bad\n"))
				pass.Reportf(other.Pos(0), "foreign diagnostic")
				return nil, nil
			},
			wantError: "outside the adapted source",
		},
		{
			name: "unexpected result",
			run: func(*goanalysis.Pass) (any, error) {
				return "result", nil
			},
			wantError: "unexpected result",
		},
		{
			name: "invalid analyzer URL",
			analyzerURL: ":not a URL",
			run: func(pass *goanalysis.Pass) (any, error) {
				pass.Report(
					goanalysis.Diagnostic{
						Pos: pass.Files[0].Name.Pos(),
						Message: "problem",
						URL: "#relative",
					},
				)
				return nil, nil
			},
			wantError: "invalid analyzer URL",
		},
		{
			name: "invalid diagnostic URL",
			analyzerURL: "https://example.test/analyzer",
			run: func(pass *goanalysis.Pass) (any, error) {
				pass.Report(
					goanalysis.Diagnostic{
						Pos: pass.Files[0].Name.Pos(),
						Message: "problem",
						URL: ":not a URL",
					},
				)
				return nil, nil
			},
			wantError: "invalid diagnostic URL",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()
				adapted, err := analysis.AdaptAnalyzer(
					&goanalysis.Analyzer{
						Name: "runtime",
						Doc: "exercises runtime validation",
						URL: test.analyzerURL,
						Run: test.run,
					},
					adapterOptions("runtime-analyzer"),
				)
				if err != nil {
					t.Fatal(err)
				}
				registry, err := rules.NewRegistry(adapted)
				if err != nil {
					t.Fatal(err)
				}
				file, err := source.Load(
					"/project/source.go",
					[]byte("package sample\n"),
				)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := analysis.Run(
					context.Background(),
					file,
					registry,
					analysis.RunOptions{Preset: rules.PresetCorrectness},
				);
					err == nil ||
						!strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("Run() error = %v, want %q", err, test.wantError)
				}
			},
		)
	}
}

func adapterOptions(id string) analysis.AnalyzerAdapterOptions {
	return analysis.AnalyzerAdapterOptions{
		Metadata: analysisMetadata(id, rules.NodeFile, false),
	}
}

func TestAdaptAnalyzerRejectsImportGraphWithFacts(t *testing.T) {
	t.Parallel()

	analyzer := &goanalysis.Analyzer{
		Name: "graphfacts",
		Doc: "asks for the import graph and exports facts",
		Requires: []*goanalysis.Analyzer{importgraph.New()},
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("graph-facts")
	options.Metadata.Requirement = rules.RequireTypes
	_, err := analysis.AdaptAnalyzer(analyzer, options)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			"import graph is not available to analyzers with facts",
		) {
		t.Fatalf("AdaptAnalyzer() error = %v", err)
	}
}

// readingResult is an analyzer result that reports directory reads.
type readingResult struct{}

func (*readingResult) DirectoryReads() map[string]cache.Digest {
	return map[string]cache.Digest{}
}

func TestAdaptAnalyzerRejectsDirectoryReadsWithFacts(t *testing.T) {
	t.Parallel()

	analyzer := &goanalysis.Analyzer{
		Name: "readingfacts",
		Doc: "lists directories and exports facts",
		ResultType: reflect.TypeFor[*readingResult](),
		Run: func(*goanalysis.Pass) (any, error) {
			return &readingResult{}, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	options := adapterOptions("reading-facts")
	options.Metadata.Requirement = rules.RequireTypes
	_, err := analysis.AdaptAnalyzer(analyzer, options)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			"directory reads are not available to analyzers with facts",
		) {
		t.Fatalf("AdaptAnalyzer() error = %v", err)
	}
}

func TestAdaptAnalyzerRejectsDirectoryReadsFromPrerequisites(t *testing.T) {
	t.Parallel()

	prerequisite := &goanalysis.Analyzer{
		Name: "readingprerequisite",
		Doc: "lists directories for a later step",
		ResultType: reflect.TypeFor[*readingResult](),
		Run: func(*goanalysis.Pass) (any, error) {
			return &readingResult{}, nil
		},
	}
	analyzer := &goanalysis.Analyzer{
		Name: "readingfinal",
		Doc: "uses a prerequisite's directory listing",
		Requires: []*goanalysis.Analyzer{prerequisite},
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
	}
	options := adapterOptions("reading-prerequisite")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	_, err := analysis.AdaptAnalyzer(analyzer, options)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			`prerequisite "readingprerequisite" reports directory reads`,
		) {
		t.Fatalf("AdaptAnalyzer() error = %v", err)
	}
}

func TestAdaptAnalyzerRejectsDirectoryReadsWithPrerequisiteFacts(t *testing.T) {
	t.Parallel()

	prerequisite := &goanalysis.Analyzer{
		Name: "factprerequisite",
		Doc: "exports facts for a later step",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(adapterFact)},
	}
	analyzer := &goanalysis.Analyzer{
		Name: "readingafterfacts",
		Doc: "lists directories after a fact-bearing step",
		Requires: []*goanalysis.Analyzer{prerequisite},
		ResultType: reflect.TypeFor[*readingResult](),
		Run: func(*goanalysis.Pass) (any, error) {
			return &readingResult{}, nil
		},
	}
	options := adapterOptions("reading-after-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	_, err := analysis.AdaptAnalyzer(analyzer, options)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			"directory reads are not available to analyzers with facts",
		) {
		t.Fatalf("AdaptAnalyzer() error = %v", err)
	}
}

func TestAdaptAnalyzerRejectsCompiledSyntaxOutsidePolicyRules(t *testing.T) {
	t.Parallel()

	analyzer := &goanalysis.Analyzer{
		Name: "compiled",
		Doc: "asks for compiled syntax",
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
	}
	options := adapterOptions("compiled-syntax-analyzer")
	options.CompiledSyntax = true
	if _, err := analysis.AdaptAnalyzer(analyzer, options);
		err == nil || !strings.Contains(err.Error(), "only to policy analyzers") {
		t.Fatalf("AdaptAnalyzer() compiled syntax error = %v", err)
	}
	if _, err := analysis.AdaptAnalyzerFactory(
		func() *goanalysis.Analyzer {
			return &goanalysis.Analyzer{
				Name: "compiled",
				Doc: "asks for compiled syntax",
				Run: func(*goanalysis.Pass) (any, error) {
					return nil, nil
				},
			}
		},
		options,
	);
		err == nil || !strings.Contains(err.Error(), "only to policy analyzers") {
		t.Fatalf("AdaptAnalyzerFactory() compiled syntax error = %v", err)
	}
}

func TestAdaptAnalyzerSkipsGeneratedOnlyRootsNothingNeeds(t *testing.T) {
	const generated = "// Code generated by fixture. DO NOT EDIT.\n"
	tests := []struct {
		name string
		filter bool
		gen string
		wantRuns []string
		wantDiagnostics int
	}{
		{
			name: "imported root runs and unimported root is skipped",
			gen: "package gen\nfunc Wrap(values ...any) {}\n",
			wantRuns: []string{"example.com/roots/app", "example.com/roots/gen"},
			wantDiagnostics: 1,
		},
		{
			name: "filter rules out the imported root",
			filter: true,
			gen: "package gen\nconst Value = 1\n",
			wantRuns: []string{"example.com/roots/app"},
		},
		{
			name: "filter keeps an imported root that may export",
			filter: true,
			gen: "package gen\nfunc Wrap(values ...any) {}\n",
			wantRuns: []string{"example.com/roots/app", "example.com/roots/gen"},
			wantDiagnostics: 1,
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				root := t.TempDir()
				writeTypesFixture(
					t,
					filepath.Join(root, "go.mod"),
					"module example.com/roots\n\ngo 1.26.0\n",
				)
				writeTypesFixture(
					t,
					filepath.Join(root, "gen", "gen.go"),
					generated + test.gen,
				)
				writeTypesFixture(
					t,
					filepath.Join(root, "lone", "lone.go"),
					generated + "package lone\nfunc Wrap(values ...any) {}\n",
				)
				appPath := filepath.Join(root, "app", "app.go")
				writeTypesFixture(
					t,
					appPath,
					"package app\nimport _ \"example.com/roots/gen\"\n",
				)
				var runs []string
				analyzer := &goanalysis.Analyzer{
					Name: "rootfacts",
					Doc: "exports a fact from packages with variadic declarations",
					Run: func(pass *goanalysis.Pass) (any, error) {
						runs = append(runs, pass.Pkg.Path())
						for _, file := range pass.Files {
							input, err := pass.ReadFile(
								pass.Fset.File(file.Pos()).Name(),
							)
							if err != nil {
								return nil, err
							}
							if bytes.Contains(input, []byte("...")) {
								pass.ExportPackageFact(
									&packageScopeFact{
										Value: "variadic",
									},
								)
							}
						}
						for _, imported := range pass.Pkg.Imports() {
							fact := new(packageScopeFact)
							if pass.ImportPackageFact(imported, fact) {
								pass.ReportRangef(
									pass.Files[0].Name,
									"%s",
									fact.Value,
								)
							}
						}
						return nil, nil
					},
					FactTypes: []goanalysis.Fact{new(packageScopeFact)},
				}
				options := adapterOptions("root-facts")
				options.Metadata.Requirement = rules.RequireTypes
				options.ReadOnlyAudited = true
				if test.filter {
					options.DependencyFactFilter = &analysis.AnalyzerDependencyFactFilter{
						Identity: "variadic-source-v1",
						PackageMayExport: func(
							sources []analysis.AnalyzerDependencyFactSource,
						) (bool, error) {
							for _, source := range sources {
								if bytes.Contains(
									source.Bytes,
									[]byte("..."),
								) {
									return true, nil
								}
							}
							return false, nil
						},
						Audited: true,
					}
				}
				adapted, err := analysis.AdaptAnalyzer(analyzer, options)
				if err != nil {
					t.Fatal(err)
				}
				registry, err := rules.NewRegistry(adapted)
				if err != nil {
					t.Fatal(err)
				}
				result, err := analysis.RunPackages(
					context.Background(),
					registry,
					analysis.RunOptions{Preset: rules.PresetCorrectness},
					analysis.PackageLoadOptions{
						Dir: root,
						Patterns: []string{"./..."},
						ModuleMode: analysis.ModuleReadonly,
					},
				)
				if err != nil {
					t.Fatal(err)
				}
				sort.Strings(runs)
				diagnostics := 0
				for _, file := range result.Files {
					if file.Path == appPath {
						diagnostics += len(file.Diagnostics)
					} else if len(file.Diagnostics) != 0 {
						t.Fatalf("generated file diagnostics = %#v", file)
					}
				}
				if !reflect.DeepEqual(runs, test.wantRuns) ||
					diagnostics != test.wantDiagnostics {
					t.Fatalf(
						"runs = %v, want %v; app diagnostics = %d, want %d",
						runs,
						test.wantRuns,
						diagnostics,
						test.wantDiagnostics,
					)
				}
			},
		)
	}
}

func TestAdaptAnalyzerRunsGeneratedOnlyRootImportedOnlyByExternalTest(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/roots\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "gen", "gen.go"),
		"// Code generated by fixture. DO NOT EDIT.\npackage gen\nfunc Wrap(values ...any) {}\n",
	)
	testPath := filepath.Join(root, "gen", "gen_test.go")
	writeTypesFixture(t, testPath, "package gen_test\nimport _ \"example.com/roots/gen\"\n")
	var runs []string
	analyzer := &goanalysis.Analyzer{
		Name: "testrootfacts",
		Doc: "exports a fact from packages with variadic declarations",
		Run: func(pass *goanalysis.Pass) (any, error) {
			runs = append(runs, pass.Pkg.Path())
			for _, file := range pass.Files {
				input, err := pass.ReadFile(pass.Fset.File(file.Pos()).Name())
				if err != nil {
					return nil, err
				}
				if bytes.Contains(input, []byte("...")) {
					pass.ExportPackageFact(&packageScopeFact{Value: "variadic"})
				}
			}
			for _, imported := range pass.Pkg.Imports() {
				fact := new(packageScopeFact)
				if pass.ImportPackageFact(imported, fact) {
					pass.ReportRangef(pass.Files[0].Name, "%s", fact.Value)
				}
			}
			return nil, nil
		},
		FactTypes: []goanalysis.Fact{new(packageScopeFact)},
	}
	options := adapterOptions("test-root-facts")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(analyzer, options)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	ranGenerated := false
	for _, path := range runs {
		ranGenerated = ranGenerated || path == "example.com/roots/gen"
	}
	diagnostics := 0
	for _, file := range result.Files {
		if file.Path == testPath {
			diagnostics += len(file.Diagnostics)
		}
	}
	if !ranGenerated || diagnostics != 1 {
		t.Fatalf(
			"runs = %v, external test diagnostics = %d, want gen run and 1",
			runs,
			diagnostics,
		)
	}
}

func TestAdaptAnalyzerRejectsCachedResultAfterGeneratedPolicyChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adaptergenerated\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nconst _greeting_ = \"hello\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "generated.go"),
		"// Code generated by fixture. DO NOT EDIT.\n" +
			"package adaptergenerated\nimport _ \"example.com/adaptergenerated/dep\"\n",
	)

	upstream := *pkgfactanalyzer.Analyzer
	runs := 0
	run := upstream.Run
	upstream.Run = func(pass *goanalysis.Pass) (any, error) {
		runs++
		return run(pass)
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	runOptions := analysis.RunOptions{
		Preset: rules.PresetCorrectness,
		Cache: packageAnalyzerCacheOptions(store),
	}
	loadOptions := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
		Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH,
	}
	lint := func(runOnGenerated bool) analysis.PackageResult {
		t.Helper()
		options := adapterOptions("generated-policy-cache")
		options.Metadata.Requirement = rules.RequireTypes
		options.Metadata.RunOnGenerated = runOnGenerated
		options.ReadOnlyAudited = true
		adapted, err := analysis.AdaptAnalyzer(&upstream, options)
		if err != nil {
			t.Fatal(err)
		}
		registry, err := rules.NewRegistry(adapted)
		if err != nil {
			t.Fatal(err)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			loadOptions,
		)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	first := lint(false)
	if len(first.Files) != 1 || len(first.Files[0].Diagnostics) != 0 {
		t.Fatalf("generated-disabled adapted result = %#v", first)
	}
	coldRuns := runs
	second := lint(true)
	if runs == coldRuns ||
		len(second.Files) != 1 ||
		len(second.Files[0].Diagnostics) != 1 ||
		second.Files[0].Diagnostics[0].Message != `greeting="hello"` {
		t.Fatalf(
			"generated-enabled adapted runs = %d (cold %d), result = %#v",
			runs,
			coldRuns,
			second,
		)
	}
}

func TestAdaptAnalyzerRejectsCachedResultAfterFixMappingChanges(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapterfixmapping\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "dep", "dep.go"),
		"package dep\nconst _greeting_ = \"hello\"\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "main.go"),
		"package adapterfixmapping\nimport _ \"example.com/adapterfixmapping/dep\"\nconst Value = 1\n",
	)
	// Sources written just before a run are too recent to key the cache by.
	backdate(t, root)

	upstream := *pkgfactanalyzer.Analyzer
	runs := 0
	run := upstream.Run
	upstream.Run = func(pass *goanalysis.Pass) (any, error) {
		runs++
		result, err := run(pass)
		for _, file := range pass.Files {
			for _, declaration := range file.Decls {
				general, ok := declaration.(*ast.GenDecl)
				if !ok || general.Tok != token.CONST {
					continue
				}
				value := general.Specs[0].(*ast.ValueSpec).Values[0]
				pass.Report(
					goanalysis.Diagnostic{
						Pos: value.Pos(),
						End: value.End(),
						Message: "replace the value",
						SuggestedFixes: []goanalysis.SuggestedFix{
							{
								Message: "Replace value",
								TextEdits: []goanalysis.TextEdit{
									{
										Pos: value.Pos(),
										End: value.End(),
										NewText: []byte(
											"2",
										),
									},
								},
							},
						},
					},
				)
			}
		}
		return result, err
	}
	store, err := cache.Open(filepath.Join(t.TempDir(), "cache"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(
		func() {
			if err := store.Close(); err != nil {
				t.Error(err)
			}
		},
	)
	runOptions := analysis.RunOptions{
		Preset: rules.PresetCorrectness,
		Cache: packageAnalyzerCacheOptions(store),
	}
	loadOptions := analysis.PackageLoadOptions{
		Dir: root,
		Patterns: []string{"."},
		ModuleMode: analysis.ModuleReadonly,
		Env: append(os.Environ(), "CGO_ENABLED=0", "GOENV=off"),
		GOOS: runtime.GOOS,
		GOARCH: runtime.GOARCH,
	}
	lint := func(importPath string) []rules.ImportRequirement {
		t.Helper()
		options := adapterOptions("fix-mapping-cache")
		options.Metadata.Requirement = rules.RequireTypes
		options.ReadOnlyAudited = true
		options.SuggestedFixes = []analysis.AnalyzerFixMapping{
			{
				Message: "Replace value",
				Name: "replace-value",
				Description: "replace the value",
				Safety: rules.FixSafe,
				Audited: true,
				RequiredImports: []rules.ImportRequirement{
					{Path: importPath, Name: importPath},
				},
			},
		}
		adapted, err := analysis.AdaptAnalyzer(&upstream, options)
		if err != nil {
			t.Fatal(err)
		}
		registry, err := rules.NewRegistry(adapted)
		if err != nil {
			t.Fatal(err)
		}
		result, err := analysis.RunPackages(
			context.Background(),
			registry,
			runOptions,
			loadOptions,
		)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range result.Files {
			for _, diagnostic := range file.Diagnostics {
				if len(diagnostic.Fixes) == 1 {
					return diagnostic.Fixes[0].RequiredImports
				}
			}
		}
		t.Fatalf("fix-mapping result has no fix = %#v", result)
		return nil
	}

	first := lint("net")
	coldRuns := runs
	repeated := lint("net")
	if runs != coldRuns ||
		!reflect.DeepEqual(first, []rules.ImportRequirement{{Path: "net", Name: "net"}}) ||
		!reflect.DeepEqual(repeated, first) {
		t.Fatalf(
			"unchanged mapping runs = %d (cold %d), imports = %#v, %#v",
			runs,
			coldRuns,
			first,
			repeated,
		)
	}
	changed := lint("strings")
	if runs == coldRuns ||
		!reflect.DeepEqual(
			changed,
			[]rules.ImportRequirement{{Path: "strings", Name: "strings"}},
		) {
		t.Fatalf(
			"changed mapping runs = %d (cold %d), imports = %#v",
			runs,
			coldRuns,
			changed,
		)
	}
}

func TestAdaptAnalyzerFactAnalyzersShareOneDependencyPass(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "dep", "dep.go"), "package dep\nconst Value = 1\n")
	rootPath := filepath.Join(root, "adapter.go")
	writeTypesFixture(t, rootPath, "package adapter\nimport _ \"example.com/adapter/dep\"\n")
	adapt := func(name string) rules.Rule {
		t.Helper()
		analyzer := &goanalysis.Analyzer{
			Name: name,
			Doc: "reports the package fact its dependency exported",
			Run: func(pass *goanalysis.Pass) (any, error) {
				if pass.Pkg.Path() == "example.com/adapter/dep" {
					pass.ExportPackageFact(&packageScopeFact{Value: name})
					return nil, nil
				}
				for _, imported := range pass.Pkg.Imports() {
					fact := new(packageScopeFact)
					if pass.ImportPackageFact(imported, fact) {
						pass.ReportRangef(
							pass.Files[0].Name,
							"%s",
							fact.Value,
						)
					}
				}
				return nil, nil
			},
			FactTypes: []goanalysis.Fact{new(packageScopeFact)},
		}
		options := adapterOptions(name + "-rule")
		options.Metadata.Requirement = rules.RequireTypes
		options.ReadOnlyAudited = true
		adapted, err := analysis.AdaptAnalyzer(analyzer, options)
		if err != nil {
			t.Fatal(err)
		}
		return adapted
	}
	registry, err := rules.NewRegistry(adapt("first"), adapt("second"))
	if err != nil {
		t.Fatal(err)
	}
	statistics := analysis.NewStatistics()
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness, Statistics: statistics},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			messages = append(messages, diagnostic.RuleID + ": " + diagnostic.Message)
		}
	}
	slices.Sort(messages)
	if want := []string{"first-rule: first", "second-rule: second"};
		!slices.Equal(messages, want) {
		t.Fatalf("diagnostics = %q, want %q", messages, want)
	}
	// The main load, one wave metadata load, one dependency wave and one
	// root reload serve both analyzers.
	if loads := statistics.Snapshot().PackageLoads.Calls; loads != 4 {
		t.Fatalf("package loads = %d, want 4", loads)
	}
}

func TestAdaptAnalyzerSharedPassRespectsEachDependencyFilter(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/adapter\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "a", "a.go"), "package a\nconst Value = 1\n")
	writeTypesFixture(
		t,
		filepath.Join(root, "b", "b.go"),
		"package b\n// exporter\nconst Value = 2\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "adapter.go"),
		"package adapter\nimport (\n\t_ \"example.com/adapter/a\"\n\t_ \"example.com/adapter/b\"\n)\n",
	)
	var mu sync.Mutex
	ranOn := make(map[string][]string)
	adapt := func(name string, filtered bool) rules.Rule {
		t.Helper()
		analyzer := &goanalysis.Analyzer{
			Name: name,
			Doc: "records its packages and reports the facts it imports",
			Run: func(pass *goanalysis.Pass) (any, error) {
				mu.Lock()
				ranOn[name] = append(ranOn[name], pass.Pkg.Path())
				mu.Unlock()
				if pass.Pkg.Path() != "example.com/adapter" {
					pass.ExportPackageFact(
						&packageScopeFact{Value: pass.Pkg.Path()},
					)
					return nil, nil
				}
				for _, fact := range pass.AllPackageFacts() {
					pass.ReportRangef(
						pass.Files[0].Name,
						"%s",
						fact.Fact.(*packageScopeFact).Value,
					)
				}
				return nil, nil
			},
			FactTypes: []goanalysis.Fact{new(packageScopeFact)},
		}
		options := adapterOptions(name + "-rule")
		options.Metadata.Requirement = rules.RequireTypes
		options.ReadOnlyAudited = true
		if filtered {
			options.DependencyFactFilter = &analysis.AnalyzerDependencyFactFilter{
				Identity: "exporter-comment-v1",
				PackageMayExport: func(
					sources []analysis.AnalyzerDependencyFactSource,
				) (bool, error) {
					for _, source := range sources {
						if bytes.Contains(
							source.Bytes,
							[]byte("// exporter"),
						) {
							return true, nil
						}
					}
					return false, nil
				},
				Audited: true,
			}
		}
		adapted, err := analysis.AdaptAnalyzer(analyzer, options)
		if err != nil {
			t.Fatal(err)
		}
		return adapted
	}
	registry, err := rules.NewRegistry(adapt("filtered", true), adapt("open", false))
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	var messages []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			messages = append(messages, diagnostic.RuleID + ": " + diagnostic.Message)
		}
	}
	slices.Sort(messages)
	want := []string{
		"filtered-rule: example.com/adapter/b",
		"open-rule: example.com/adapter/a",
		"open-rule: example.com/adapter/b",
	}
	if !slices.Equal(messages, want) {
		t.Fatalf("diagnostics = %q, want %q", messages, want)
	}
	// The filter keeps package a out of the filtered analyzer's runs, while
	// the open analyzer runs on every package in dependency order.
	if got := ranOn["filtered"];
		!slices.Equal(got, []string{"example.com/adapter/b", "example.com/adapter"}) {
		t.Fatalf("filtered analyzer ran on %q", got)
	}
	if got := ranOn["open"];
		!slices.Equal(
			got,
			[]string{
				"example.com/adapter/a",
				"example.com/adapter/b",
				"example.com/adapter",
			},
		) {
		t.Fatalf("open analyzer ran on %q", got)
	}
}
