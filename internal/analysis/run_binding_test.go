package analysis_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// runBindingAnalyzer reports nothing itself; its run binding reports one
// diagnostic per configured key, with the key as the category. It requires
// the shared upstream inspect analyzer, as a composite suite does.
func runBindingAnalyzer() *goanalysis.Analyzer {
	return &goanalysis.Analyzer{
		Name: "keyed",
		Doc: "reports configured keys",
		Requires: []*goanalysis.Analyzer{inspect.Analyzer},
		Run: func(*goanalysis.Pass) (any, error) {
			return nil, nil
		},
	}
}

func runBindingOptions() analysis.AnalyzerAdapterOptions {
	keys := rules.StringsOption([]string{"first"})
	options := adapterOptions("keyed-analyzer")
	options.Metadata.Requirement = rules.RequireTypes
	options.Metadata.Options = []rules.OptionMetadata{
		{
			Name: "keys",
			Summary: "keys to report",
			Kind: rules.OptionStrings,
			Default: &keys,
		},
	}
	options.ReadOnlyAudited = true
	options.RunBinding = &analysis.AnalyzerRunBinding{
		Options: []string{"keys"},
		Build: func(
			configured rules.OptionSet,
		) (func(*goanalysis.Pass) (any, error), error) {
			keys, _ := configured.Strings("keys")
			if len(keys) == 0 {
				return nil, errors.New("keys select nothing")
			}
			return func(pass *goanalysis.Pass) (any, error) {
				if pass.ResultOf[inspect.Analyzer] == nil {
					return nil, errors.New("inspect result is missing")
				}
				for _, key := range keys {
					pass.Report(
						goanalysis.Diagnostic{
							Pos: pass.Files[0].Name.Pos(),
							Category: key,
							Message: "key " + key,
						},
					)
				}
				return nil, nil
			}, nil
		},
	}
	return options
}

func runKeyedPackage(
	t *testing.T,
	registry *rules.Registry,
	keys []string,
) (analysis.PackageResult, error) {
	t.Helper()
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/keyed\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "keyed.go"), "package keyed\n")
	ruleOptions := map[string]rules.OptionSet{}
	if keys != nil {
		ruleOptions["keyed-analyzer"] = rules.NewOptionSet(
			map[string]rules.OptionValue{"keys": rules.StringsOption(keys)},
		)
	}
	return analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{Preset: rules.PresetCorrectness, RuleOptions: ruleOptions},
		analysis.PackageLoadOptions{Dir: root, Patterns: []string{"."}},
	)
}

func TestAdaptAnalyzerRunBindingBuildsTheRunFromRuleOptions(t *testing.T) {
	t.Parallel()

	adapted, err := analysis.AdaptAnalyzer(runBindingAnalyzer(), runBindingOptions())
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rules.NewRegistry(adapted)
	if err != nil {
		t.Fatal(err)
	}
	keys := func(result analysis.PackageResult) []string {
		if len(result.Files) != 1 {
			t.Fatalf("keyed result = %#v", result)
		}
		found := make([]string, 0)
		for _, diagnostic := range result.Files[0].Diagnostics {
			found = append(found, diagnostic.MessageKey)
		}
		return found
	}
	defaults, err := runKeyedPackage(t, registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(defaults); strings.Join(got, ",") != "first" {
		t.Fatalf("default keys = %#v", got)
	}
	configured, err := runKeyedPackage(t, registry, []string{"second", "third"})
	if err != nil {
		t.Fatal(err)
	}
	if got := keys(configured); strings.Join(got, ",") != "second,third" {
		t.Fatalf("configured keys = %#v", got)
	}
	if _, err := runKeyedPackage(t, registry, []string{});
		err == nil || !strings.Contains(err.Error(), "keys select nothing") {
		t.Fatalf("empty keys error = %v", err)
	}
	_, err = registry.ResolveOptions(
		rules.ResolveOptions{
			Overrides: map[string]rules.Severity{"keyed-analyzer": rules.SeverityWarn},
			RuleOptions: map[string]rules.OptionSet{
				"keyed-analyzer": rules.NewOptionSet(
					map[string]rules.OptionValue{
						"keys": rules.StringsOption(nil),
					},
				),
			},
		},
	)
	if err == nil || err.Error() != `rule "keyed-analyzer" options: keys select nothing` {
		t.Fatalf("ResolveOptions() empty keys error = %v", err)
	}
}

func TestAdaptAnalyzerWithoutRunBindingAcceptsEveryOptionSet(t *testing.T) {
	t.Parallel()

	options := adapterOptions("plain-analyzer")
	options.Metadata.Requirement = rules.RequireTypes
	options.ReadOnlyAudited = true
	adapted, err := analysis.AdaptAnalyzer(runBindingAnalyzer(), options)
	if err != nil {
		t.Fatal(err)
	}
	validator, found := adapted.(rules.OptionValidator)
	if !found {
		t.Fatalf("adapted package analyzer %T does not validate options", adapted)
	}
	if err := validator.ValidateOptions(rules.OptionSet{}); err != nil {
		t.Fatalf("ValidateOptions() error = %v", err)
	}
}

func TestAdaptAnalyzerRejectsInvalidRunBindings(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		mutate func(*analysis.AnalyzerAdapterOptions)
		wantError string
	}{
		{
			name: "missing build",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.RunBinding.Build = nil
			},
			wantError: "run binding requires a build function",
		},
		{
			name: "no options",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.RunBinding.Options = nil
			},
			wantError: "run binding requires options",
		},
		{
			name: "syntax requirement",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.Metadata.Requirement = rules.RequireSyntax
			},
			wantError: "run binding requires typed package execution",
		},
		{
			name: "unknown option",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.RunBinding.Options = []string{"missing"}
			},
			wantError: "run binding references unknown option \"missing\"",
		},
		{
			name: "duplicate option",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.RunBinding.Options = []string{"keys", "keys"}
			},
			wantError: "option \"keys\" is bound more than once",
		},
		{
			name: "required option",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.Metadata.Options[0].Default = nil
				options.Metadata.Options[0].Required = true
			},
			wantError: "run-bound option \"keys\" requires a default",
		},
		{
			name: "unbound option",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				options.Metadata.Options = append(
					options.Metadata.Options,
					rules.OptionMetadata{
						Name: "other",
						Summary: "another option",
						Kind: rules.OptionBoolean,
						Required: true,
					},
				)
			},
			wantError: "native option \"other\" has no analyzer flag binding",
		},
		{
			name: "invalid defaults",
			mutate: func(options *analysis.AnalyzerAdapterOptions) {
				empty := rules.StringsOption(nil)
				options.Metadata.Options[0].Default = &empty
			},
			wantError: "run binding rejects the default options: keys select nothing",
		},
	}
	for _, test := range tests {
		t.Run(
			test.name,
			func(t *testing.T) {
				t.Parallel()

				options := runBindingOptions()
				test.mutate(&options)
				_, err := analysis.AdaptAnalyzer(runBindingAnalyzer(), options)
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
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

func TestAdaptAnalyzerFactoryRejectsRunBindings(t *testing.T) {
	t.Parallel()

	_, err := analysis.AdaptAnalyzerFactory(
		func() *goanalysis.Analyzer {
			return &goanalysis.Analyzer{
				Name: "keyed",
				Doc: "reports configured keys",
				Run: func(*goanalysis.Pass) (any, error) {
					return nil, nil
				},
			}
		},
		runBindingOptions(),
	)
	if err == nil ||
		!strings.Contains(
			err.Error(),
			"run binding cannot combine with an analyzer factory",
		) {
		t.Fatalf("AdaptAnalyzerFactory() error = %v", err)
	}
}
