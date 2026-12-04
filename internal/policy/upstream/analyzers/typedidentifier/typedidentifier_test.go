package typedidentifier_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/typedidentifier"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	t.Parallel()

	analyzer, err := typedidentifier.New(
		typedidentifier.Options{
			Packages: []string{"domain/...", "domaintree/orders"},
			AllowedPackages: []string{"domain/wire/..."},
		},
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"domain",
		"domain/wire",
		"domain/wire/json",
		"domaintree/orders",
		"domaintree/orders/generated",
		"outside",
	)
}

func TestUnconfiguredAnalyzerIsInactive(t *testing.T) {
	t.Parallel()

	results := analysistest.Run(
		&recordingT{},
		analysistest.TestData(),
		typedidentifier.Analyzer,
		"domain",
	)
	if len(results) == 0 {
		t.Fatal("analysistest.Run() returned no results")
	}
	for _, result := range results {
		if len(result.Diagnostics) != 0 {
			t.Fatalf(
				"%s diagnostics = %d, want 0 without configuration",
				result.Pass.Pkg.Path(),
				len(result.Diagnostics),
			)
		}
	}
}

func TestAllowedPackageExemptsGovernedPackage(t *testing.T) {
	t.Parallel()

	analyzer, err := typedidentifier.New(
		typedidentifier.Options{
			Packages: []string{"domaintree/orders"},
			AllowedPackages: []string{"domaintree/orders"},
		},
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	results := analysistest.Run(
		&recordingT{},
		analysistest.TestData(),
		analyzer,
		"domaintree/orders",
	)
	if len(results) != 1 || len(results[0].Diagnostics) != 0 {
		t.Fatalf("results = %#v, want one package without diagnostics", results)
	}
}

func TestNewRejectsInvalidPackages(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		options typedidentifier.Options
		message string
	}{
		"empty": {
			typedidentifier.Options{Packages: []string{""}},
			`typed identifier package ""`,
		},
		"wildcard": {
			typedidentifier.Options{Packages: []string{"example.com/*"}},
			"typed identifier package",
		},
		"unclean": {
			typedidentifier.Options{Packages: []string{"example.com/domain/"}},
			"clean import path",
		},
		"absolute": {
			typedidentifier.Options{Packages: []string{"/example.com/domain"}},
			"clean import path",
		},
		"dot": {typedidentifier.Options{Packages: []string{"."}}, "clean import path"},
		"inner tree": {
			typedidentifier.Options{Packages: []string{"example.com/.../domain"}},
			"clean import path",
		},
		"overlap": {
			typedidentifier.Options{
				Packages: []string{
					"example.com/domain/...",
					"example.com/domain/orders",
				},
			},
			`typed identifier package "example.com/domain/orders" overlaps another entry`,
		},
		"reverse overlap": {
			typedidentifier.Options{
				Packages: []string{
					"example.com/domain/orders",
					"example.com/domain/...",
				},
			},
			"overlaps another entry",
		},
		"invalid allowed": {
			typedidentifier.Options{
				Packages: []string{"example.com/domain/..."},
				AllowedPackages: []string{"example.com/domain/*"},
			},
			`typed identifier allowed package "example.com/domain/*"`,
		},
		"overlapping allowed": {
			typedidentifier.Options{
				Packages: []string{"example.com/domain/..."},
				AllowedPackages: []string{
					"example.com/domain/wire",
					"example.com/domain/wire",
				},
			},
			"typed identifier allowed package \"example.com/domain/wire\" overlaps another entry",
		},
		"allowed outside": {
			typedidentifier.Options{
				Packages: []string{"example.com/domain"},
				AllowedPackages: []string{"example.com/domain/wire"},
			},
			`typed identifier allowed package "example.com/domain/wire" is outside every typed identifier package`,
		},
		"allowed tree under exact package": {
			typedidentifier.Options{
				Packages: []string{"example.com/domain"},
				AllowedPackages: []string{"example.com/domain/..."},
			},
			`typed identifier allowed package "example.com/domain/..." is outside`,
		},
		"allowed without packages": {
			typedidentifier.Options{
				AllowedPackages: []string{"example.com/domain/wire/..."},
			},
			`typed identifier allowed package "example.com/domain/wire/..." is outside`,
		},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				analyzer, err := typedidentifier.New(test.options)
				if err == nil || analyzer != nil {
					t.Fatalf(
						"New(%#v) = %v, %v; want error",
						test.options,
						analyzer,
						err,
					)
				}
				if !strings.Contains(err.Error(), test.message) {
					t.Fatalf(
						"New(%#v) error = %v, want %q",
						test.options,
						err,
						test.message,
					)
				}
			},
		)
	}
}

func TestRuleMetadata(t *testing.T) {
	t.Parallel()

	if err := typedidentifier.Rule.Validate(); err != nil {
		t.Fatalf("Rule.Validate() error = %v", err)
	}
	if typedidentifier.Rule.ID != "domain/typed-identifier" {
		t.Fatalf("Rule.ID = %q", typedidentifier.Rule.ID)
	}
	if typedidentifier.Analyzer == nil ||
		typedidentifier.Analyzer.Name != "typedidentifier" ||
		len(typedidentifier.Analyzer.Requires) != 0 {
		t.Fatalf("Analyzer = %#v", typedidentifier.Analyzer)
	}
}

// recordingT lets a test inspect diagnostics without analysistest failing on
// unexpected findings.
type recordingT struct{}

func (*recordingT) Errorf(string, ...any) {}
