package idempotentmutation_test

import (
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/policy/upstream/analyzers/idempotentmutation"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	t.Parallel()

	analyzer, err := idempotentmutation.New(
		idempotentmutation.Options{
			Packages: []string{
				"rpc",
				"web",
				"wrapped",
				"dispatched",
				"routes",
				"rpctree/...",
			},
		},
	)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	analysistest.Run(
		t,
		analysistest.TestData(),
		analyzer,
		"rpc",
		"web",
		"wrapped",
		"dispatched",
		"routes",
		"rpctree/child",
		"outside",
	)
}

func TestUnconfiguredAnalyzerIsInactive(t *testing.T) {
	t.Parallel()

	results := analysistest.Run(
		&recordingT{},
		analysistest.TestData(),
		idempotentmutation.Analyzer,
		"rpc",
		"web",
	)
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

func TestNewRejectsInvalidPackages(t *testing.T) {
	t.Parallel()

	cases := map[string][]string{
		"empty": {""},
		"wildcard": {"example.com/*"},
		"unclean": {"example.com/rpc/"},
		"absolute": {"/example.com/rpc"},
		"dot": {"."},
		"inner tree": {"example.com/.../rpc"},
		"overlap": {"example.com/rpc/...", "example.com/rpc/orders"},
		"duplicate": {"example.com/rpc", "example.com/rpc"},
	}
	for name, packages := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				analyzer, err := idempotentmutation.New(
					idempotentmutation.Options{Packages: packages},
				)
				if err == nil || analyzer != nil {
					t.Fatalf(
						"New(%q) = %v, %v; want error",
						packages,
						analyzer,
						err,
					)
				}
				if !strings.Contains(err.Error(), "idempotent mutation package") {
					t.Fatalf("New(%q) error = %v", packages, err)
				}
			},
		)
	}
}

func TestRuleMetadata(t *testing.T) {
	t.Parallel()

	if err := idempotentmutation.Rule.Validate(); err != nil {
		t.Fatalf("Rule.Validate() error = %v", err)
	}
	if idempotentmutation.Rule.ID != "resilience/idempotent-mutation" {
		t.Fatalf("Rule.ID = %q", idempotentmutation.Rule.ID)
	}
	if idempotentmutation.Analyzer == nil ||
		idempotentmutation.Analyzer.Name != "idempotentmutation" {
		t.Fatalf("Analyzer = %#v", idempotentmutation.Analyzer)
	}
}

// recordingT lets a test inspect diagnostics without analysistest failing on
// unexpected findings.
type recordingT struct{}

func (*recordingT) Errorf(string, ...any) {}
